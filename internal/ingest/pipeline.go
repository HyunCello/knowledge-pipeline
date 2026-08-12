package ingest

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Extractor extracts entities (nodes+edges) from text via NER pipeline.

// epistemicLabelFor maps a created_by provenance to an epistemic label
// (Hindsight 4-network, arxiv 2512.12818 §3.1).
//
//   - slack_ingest, linear_ingest, hermes → "Fact" (extracted from source)
//   - llm → "Inference" (LLM-inferred)
//   - "" → "" (no label)
func epistemicLabelFor(createdBy string) string {
	switch createdBy {
	case "slack_ingest", "linear_ingest", "hermes", "slack_image_ingest":
		return "Fact"
	case "llm", "ner":
		return "Inference"
	default:
		return ""
	}
}
type Extractor interface {
	Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error)
}

// ContextExtractor extends Extractor with ResolveContext support.
// If an adapter implements this, the pipeline will call ExtractWithContext
// instead of Extract, enabling 4-tier entity resolution.
type ContextExtractor interface {
	ExtractWithContext(ctx context.Context, text string, source string, resolveCtx *ResolveContext) ([]model.Node, []model.Edge, error)
}

// PipelineConfig holds configuration for the ingest pipeline.
type PipelineConfig struct {
	// EmbedBatchSize is the number of chunks to embed in a single API call.
	EmbedBatchSize int
	// NERConcurrency limits parallel LLM extraction goroutines.
	NERConcurrency int
}

// DefaultPipelineConfig returns sensible defaults.
func DefaultPipelineConfig() PipelineConfig {
	return PipelineConfig{
		EmbedBatchSize: 4,
		NERConcurrency: 4,
	}
}

// IngestPipeline processes source documents through the chunk→VDB+KG parallel pipeline.
//
// Flow: SourceDocs → Chunk → concurrently (embed→VDB, NER→KG)
// Structured metadata (channels, users, projects, issues) is upserted separately.
type IngestPipeline struct {
	GS     store.GraphStore
	VS     store.VectorStore
	NER    Extractor
	Chunk  chunk.SourceChunker
	Config PipelineConfig
}

// NewIngestPipeline creates a pipeline with the given stores and config.
func NewIngestPipeline(gs store.GraphStore, vs store.VectorStore, ner Extractor, ch chunk.SourceChunker, cfg PipelineConfig) *IngestPipeline {
	return &IngestPipeline{
		GS:     gs,
		VS:     vs,
		NER:    ner,
		Chunk:  ch,
		Config: cfg,
	}
}

// ProcessChunks takes pre-built chunks and runs embed→VDB + NER→KG in parallel.
// Chunks must already have Source and Content populated.
// Returns counts of VDB chunks upserted, NER nodes upserted, and NER edges upserted.
func (p *IngestPipeline) ProcessChunks(ctx context.Context, chunks []model.Chunk) (vdbUpserted, nodesUpserted, edgesUpserted int, err error) {
	if len(chunks) == 0 {
		return 0, 0, 0, nil
	}

	var vdbErr, nerErr error
	var wg sync.WaitGroup

	// --- VDB path: embed + upsert ---
	wg.Add(1)
	go func() {
		defer wg.Done()
		count, err := p.embedAndUpsertVDB(ctx, chunks)
		vdbUpserted = count
		vdbErr = err
	}()

	// --- KG path: NER extract + upsert ---
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				nerErr = fmt.Errorf("KG extraction panicked: %v", r)
				log.Printf("[pipeline] PANIC recovered in KG extraction: %v", r)
			}
		}()
		nCount, eCount, err := p.extractAndUpsertKG(ctx, chunks)
		nodesUpserted = nCount
		edgesUpserted = eCount
		nerErr = err
	}()

	wg.Wait()

	if vdbErr != nil {
		return vdbUpserted, nodesUpserted, edgesUpserted, fmt.Errorf("VDB upsert: %w", vdbErr)
	}
	if nerErr != nil {
		return vdbUpserted, nodesUpserted, edgesUpserted, fmt.Errorf("NER extract: %w", nerErr)
	}

	log.Printf("[pipeline] Processed %d chunks: %d VDB, %d nodes, %d edges",
		len(chunks), vdbUpserted, nodesUpserted, edgesUpserted)
	return
}

// embedAndUpsertVDB embeds chunks in batches and upserts to VDB.
// Uses content_hash-based incremental indexing: chunks with unchanged content skip re-embedding.
// After upsert, marks all chunks as seen and sweeps stale ones.
func (p *IngestPipeline) embedAndUpsertVDB(ctx context.Context, chunks []model.Chunk) (int, error) {
	if p.VS == nil {
		log.Printf("[pipeline] No VectorStore configured, skipping VDB upsert")
		return 0, nil
	}

	batchSize := p.Config.EmbedBatchSize
	if batchSize <= 0 {
		batchSize = 16
	}

	// Phase 1: Identify which chunks need embedding (content_hash changed)
	var toEmbed []model.Chunk
	skipped := 0
	for i, c := range chunks {
		hash := model.ContentHash(c.Content)
		c.ContentHash = hash
		if p.VS.HasMatchingHash(c.ChunkID, hash) {
			skipped++
			// Metadata-only update for unchanged chunks
			if _, err := p.VS.UpsertWithHash(&c); err != nil {
				log.Printf("[pipeline] VDB metadata update chunk %s failed: %v", c.ChunkID, err)
			}
		} else {
			toEmbed = append(toEmbed, c)
		}
		_ = i
	}
	log.Printf("[pipeline] VDB: %d chunks to embed, %d skipped (hash match)", len(toEmbed), skipped)

	// Phase 2: Batch embed new/changed chunks
	embedded := 0
	for i := 0; i < len(toEmbed); i += batchSize {
		end := i + batchSize
		if end > len(toEmbed) {
			end = len(toEmbed)
		}
		batch := toEmbed[i:end]

		texts := make([]string, len(batch))
		for j, c := range batch {
			texts[j] = c.Content
		}

		embeddings, err := p.VS.Embed(texts)
		if err != nil {
			log.Printf("[pipeline] Embed batch %d-%d failed: %v", i, end, err)
			continue
		}

		for j, c := range batch {
			if j < len(embeddings) && len(embeddings[j]) > 0 {
				c.Embedding = embeddings[j]
			}
			if _, err := p.VS.UpsertWithHash(&c); err != nil {
				log.Printf("[pipeline] VDB upsert chunk %s failed: %v", c.ChunkID, err)
				continue
			}
			embedded++
		}

		log.Printf("[pipeline] Embedded + upserted batch %d-%d (%d chunks)", i, end, embedded)
	}

	// Phase 3: Mark seen + sweep stale
	seenToken := fmt.Sprintf("ingest-%d", time.Now().UnixNano())
	chunkIDs := make([]string, len(chunks))
	for i, c := range chunks {
		chunkIDs[i] = c.ChunkID
	}
	if err := p.VS.MarkSeen(chunkIDs, seenToken); err != nil {
		log.Printf("[pipeline] MarkSeen failed: %v", err)
	}

	// Determine source from chunks (all should have same source)
	if len(chunks) > 0 {
		source := chunks[0].Source
		if deleted, err := p.VS.SweepUnseen(source, seenToken); err != nil {
			log.Printf("[pipeline] SweepUnseen failed: %v", err)
		} else if deleted > 0 {
			log.Printf("[pipeline] Swept %d stale chunks for source %s", deleted, source)
		}
	}

	upserted := embedded + skipped
	log.Printf("[pipeline] VDB upsert complete: %d embedded, %d skipped, %d total", embedded, skipped, upserted)
	return upserted, nil
}

// extractAndUpsertKG runs single-pass entity+relation extraction on each chunk
// using an LLM (LightRAG-style). One chunk = one LLM call.
// No co-occurrence, no pair-based extraction, no multi-phase pipeline.
func (p *IngestPipeline) extractAndUpsertKG(ctx context.Context, chunks []model.Chunk) (int, int, error) {
	if p.NER == nil || p.GS == nil {
		log.Printf("[pipeline] No NER or GraphStore configured, skipping KG extraction")
		return 0, 0, nil
	}

	// Wire up async 2nd LLM judgment drop callback to the GraphStore.
	// When the background judge determines an entity should be dropped,
	// it calls this callback to remove the entity from the KG.
	if adapter, ok := p.NER.(*HybridEntityRelationAdapter); ok {
		hybrid := adapter.hybrid
		hybrid.SetDropCallback(func(entityNames []string) {
			for _, name := range entityNames {
				// Try to find and delete the entity by name.
				// This is best-effort — if the entity can't be found, skip silently.
				node, err := p.GS.GetNodeByDescription(name)
				if err == nil && node != nil {
					// Delete the node and its edges via DeleteNode
					if err := p.GS.DeleteNode(node.NodeID); err != nil {
						log.Printf("[pipeline] async drop: failed to delete entity %q: %v", name, err)
					} else {
						log.Printf("[pipeline] async drop: deleted entity %q (2nd LLM judgment: drop)", name)
					}
				}
			}
		})
	}

	concurrency := p.Config.NERConcurrency
	if concurrency <= 0 {
		concurrency = 8
	}

	// Build co-occurrence index from all chunks' extracted entities.
	// This is used by the resolver's Tier 3 fuzzy matching as the sim_co signal
	// (Hindsight eq. 2). We do a pre-pass: extract entities from each chunk,
	// record co-occurrence, then do the main extraction pass.
	//
	// However, to avoid double extraction, we record co-occurrence from the
	// main extraction results instead (post-hoc). The index is built incrementally
	// as results come in, and the resolver uses it for subsequent chunks.
	// This means the index is most useful for later chunks in the same batch.
	coOccurrence := NewCoOccurrenceIndex()

	// Set co-occurrence index on the adapter's resolver for context-aware
	// fuzzy matching (Hindsight eq. 2, sim_co signal).
	if adapter, ok := p.NER.(*HybridEntityRelationAdapter); ok {
		adapter.SetCoOccurrence(coOccurrence)
	}

	type kgResult struct {
		chunkIdx int
		nodes    []model.Node
		edges    []model.Edge
		err      error
	}

	results := make(chan kgResult, len(chunks))
	jobs := make(chan int, len(chunks))

	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				c := chunks[i]
				// Build ResolveContext from chunk metadata
				resolveCtx := buildResolveContextFromChunk(c)
				var nodes []model.Node
				var edges []model.Edge
				var err error
				// Use ContextExtractor if available, else fall back to Extract
				if ce, ok := p.NER.(ContextExtractor); ok {
					nodes, edges, err = ce.ExtractWithContext(ctx, c.Content, c.Source, resolveCtx)
				} else {
					nodes, edges, err = p.NER.Extract(ctx, c.Content, c.Source)
				}
				results <- kgResult{chunkIdx: i, nodes: nodes, edges: edges, err: err}
			}
		}()
	}

	go func() {
		for i := range chunks {
			jobs <- i
		}
		close(jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	totalNodes := 0
	totalEdges := 0
	processed := 0
	total := len(chunks)
	startTime := time.Now()
	for res := range results {
		processed++
		if res.err != nil {
			log.Printf("[pipeline] KG extraction error: %v", res.err)
			continue
		}
		for _, n := range res.nodes {
			if _, err := p.GS.UpsertNode(&n); err != nil {
				log.Printf("[pipeline] KG node upsert %s: %v", n.NodeID, err)
			} else {
				totalNodes++
				// Epistemic label — classify by provenance (Hindsight 4-network)
				// slack_ingest/linear_ingest/hermes → :Fact, llm → :Inference
				label := epistemicLabelFor(n.CreatedBy)
				if label == "" {
					if totalNodes <= 10 {
						log.Printf("[pipeline] epistemic: unknown created_by=%q for %q, no label", n.CreatedBy, n.NodeID)
					}
				} else {
					if ss, ok := p.GS.(store.SearchStore); ok {
						if err := ss.SetEpistemicLabel(n.NodeID, label); err != nil {
							log.Printf("[pipeline] epistemic label %q for %q: %v", label, n.NodeID, err)
						}
					} else {
						log.Printf("[pipeline] epistemic: GS does not implement SearchStore (type=%T), skipping label for %q", p.GS, n.NodeID)
					}
				}
			}
		}

		// Record co-occurrence for this chunk's entities (Hindsight eq. 2, sim_co)
		// All entity names from the same chunk are recorded as co-occurring.
		if len(res.nodes) > 1 {
			names := make([]string, 0, len(res.nodes))
			for _, n := range res.nodes {
				if n.Name != "" {
					names = append(names, n.Name)
				}
			}
			coOccurrence.RecordChunk(names)
		}
		for _, e := range res.edges {
			if _, err := p.GS.UpsertEdge(&e); err != nil {
				log.Printf("[pipeline] KG edge upsert %s: %v", e.EdgeID, err)
			} else {
				totalEdges++
			}
		}
		// Progress log every 100 chunks
		if processed%100 == 0 || processed == total {
			elapsed := time.Since(startTime).Seconds()
			rate := float64(processed) / elapsed
			remaining := float64(total-processed) / rate
			log.Printf("[pipeline] KG progress: %d/%d chunks (%.1f%%), %d nodes, %d edges, %.1f chunks/s, ETA %.0fs",
				processed, total, float64(processed)*100/float64(total),
				totalNodes, totalEdges, rate, remaining)
		}
	}

	log.Printf("[pipeline] KG done: %d nodes, %d edges from %d chunks", totalNodes, totalEdges, len(chunks))
	return totalNodes, totalEdges, nil
}

// buildResolveContextFromChunk extracts a ResolveContext from chunk metadata.
// The chunk's SourceURI, Source, and References are used to build the context.
func buildResolveContextFromChunk(c model.Chunk) *ResolveContext {
	ctx := &ResolveContext{
		Source:      c.Source,
		SourceID:    c.SourceNodeID,
		References:  c.References, // populated by source adapter (e.g., Slack author → source_uri)
		ChannelName: c.ChannelName,
	}
	if len(c.References) > 0 {
		// references present — will be used for Tier 0 resolution
	}
	return ctx
}

// UpsertStructuredNodes upserts structured metadata (channels, users, projects, etc.)
// directly to KG. These are NOT chunked — they're exact structured data.
func (p *IngestPipeline) UpsertStructuredNodes(ctx context.Context, nodes []model.Node, edges []model.Edge) (int, int, error) {
	if p.GS == nil {
		return 0, 0, nil
	}

	nodesUpserted, err := p.GS.BulkUpsertNodes(nodes)
	if err != nil {
		log.Printf("[pipeline] bulk upsert nodes: %v (falling back to individual)", err)
		// Fallback to individual upserts
		for _, n := range nodes {
			if _, err := p.GS.UpsertNode(&n); err != nil {
				log.Printf("[pipeline] structured node upsert %s: %v", n.NodeID, err)
				continue
			}
			nodesUpserted++
		}
	}

	edgesUpserted, err := p.GS.BulkUpsertEdges(edges)
	if err != nil {
		log.Printf("[pipeline] bulk upsert edges: %v (falling back to individual)", err)
		// Fallback to individual upserts
		for _, e := range edges {
			if _, err := p.GS.UpsertEdge(&e); err != nil {
				log.Printf("[pipeline] structured edge upsert %s: %v", e.EdgeID, err)
				continue
			}
			edgesUpserted++
		}
	}

	return nodesUpserted, edgesUpserted, nil
}
