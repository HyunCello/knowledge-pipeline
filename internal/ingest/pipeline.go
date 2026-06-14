package ingest

import (
	"context"
	"fmt"
	"log"
	"sync"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Extractor extracts entities (nodes+edges) from text via NER pipeline.
type Extractor interface {
	Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error)
}

// PipelineConfig holds configuration for the ingest pipeline.
type PipelineConfig struct {
	// EmbedBatchSize is the number of chunks to embed in a single API call.
	EmbedBatchSize int
	// NERConcurrency limits parallel NER extraction goroutines.
	NERConcurrency int
}

// DefaultPipelineConfig returns sensible defaults.
func DefaultPipelineConfig() PipelineConfig {
	return PipelineConfig{
		EmbedBatchSize: 16,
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
func (p *IngestPipeline) embedAndUpsertVDB(ctx context.Context, chunks []model.Chunk) (int, error) {
	if p.VS == nil {
		log.Printf("[pipeline] No VectorStore configured, skipping VDB upsert")
		return 0, nil
	}

	batchSize := p.Config.EmbedBatchSize
	if batchSize <= 0 {
		batchSize = 16
	}

	upserted := 0
	for i := 0; i < len(chunks); i += batchSize {
		end := i + batchSize
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[i:end]

		// Collect texts for embedding
		texts := make([]string, len(batch))
		for j, c := range batch {
			texts[j] = c.Content
		}

		// Call embedding API
		embeddings, err := p.VS.Embed(texts)
		if err != nil {
			log.Printf("[pipeline] Embed batch %d-%d failed: %v", i, end, err)
			continue
		}

		// Upsert each chunk with its embedding
		for j, c := range batch {
			if j < len(embeddings) && len(embeddings[j]) > 0 {
				c.Embedding = embeddings[j]
			}
			if err := p.VS.Upsert(&c); err != nil {
				log.Printf("[pipeline] VDB upsert chunk %s failed: %v", c.ChunkID, err)
				continue
			}
			upserted++
		}

		log.Printf("[pipeline] Embedded + upserted batch %d-%d (%d chunks)", i, end, upserted)
	}

	return upserted, nil
}

// extractAndUpsertKG runs NER on chunk contents and upserts entities to KG.
func (p *IngestPipeline) extractAndUpsertKG(ctx context.Context, chunks []model.Chunk) (int, int, error) {
	if p.NER == nil || p.GS == nil {
		log.Printf("[pipeline] No NER or GraphStore configured, skipping KG extraction")
		return 0, 0, nil
	}

	concurrency := p.Config.NERConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}

	// Worker pool for NER extraction
	type nerResult struct {
		nodes []model.Node
		edges []model.Edge
		err   error
	}

	results := make(chan nerResult, len(chunks))
	jobs := make(chan model.Chunk, len(chunks))

	// Start workers
	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				nodes, edges, err := p.NER.Extract(ctx, c.Content, c.Source)
				results <- nerResult{nodes: nodes, edges: edges, err: err}
			}
		}()
	}

	// Send jobs
	go func() {
		for _, c := range chunks {
			jobs <- c
		}
		close(jobs)
	}()

	// Close results channel when all workers done
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results and upsert
	totalNodes := 0
	totalEdges := 0
	for res := range results {
		if res.err != nil {
			log.Printf("[pipeline] NER extraction error: %v", res.err)
			continue
		}
		for _, n := range res.nodes {
			if _, err := p.GS.UpsertNode(&n); err != nil {
				log.Printf("[pipeline] KG node upsert %s: %v", n.NodeID, err)
			} else {
				totalNodes++
			}
		}
		for _, e := range res.edges {
			if _, err := p.GS.UpsertEdge(&e); err != nil {
				log.Printf("[pipeline] KG edge upsert %s: %v", e.EdgeID, err)
			} else {
				totalEdges++
			}
		}
	}

	return totalNodes, totalEdges, nil
}

// UpsertStructuredNodes upserts structured metadata (channels, users, projects, etc.)
// directly to KG. These are NOT chunked — they're exact structured data.
func (p *IngestPipeline) UpsertStructuredNodes(ctx context.Context, nodes []model.Node, edges []model.Edge) (int, int, error) {
	if p.GS == nil {
		return 0, 0, nil
	}

	nodesUpserted := 0
	for _, n := range nodes {
		if _, err := p.GS.UpsertNode(&n); err != nil {
			log.Printf("[pipeline] structured node upsert %s: %v", n.NodeID, err)
			continue
		}
		nodesUpserted++
	}

	edgesUpserted := 0
	for _, e := range edges {
		if _, err := p.GS.UpsertEdge(&e); err != nil {
			log.Printf("[pipeline] structured edge upsert %s: %v", e.EdgeID, err)
			continue
		}
		edgesUpserted++
	}

	return nodesUpserted, edgesUpserted, nil
}
