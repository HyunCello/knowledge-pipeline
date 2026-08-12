package ingest

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/model"
)

// ============================================================
// TDD Test Suite: IngestPipeline
//
// RED: Define expected pipeline behavior
// GREEN: Implement pipeline.go to pass
// REFACTOR: Clean up
// ============================================================

// --- Mock stores ---

type mockGraphStore struct {
	nodes []*model.Node
	edges []*model.Edge
}

func (m *mockGraphStore) UpsertNode(n *model.Node) (bool, error) {
	m.nodes = append(m.nodes, n)
	return true, nil
}

func (m *mockGraphStore) UpsertEdge(e *model.Edge) (bool, error) {
	m.edges = append(m.edges, e)
	return true, nil
}

func (m *mockGraphStore) GetNode(id string) (*model.Node, error)    { return nil, nil }
func (m *mockGraphStore) GetNodeByDescription(desc string) (*model.Node, error) { return nil, nil }
func (m *mockGraphStore) InsertNode(n *model.Node) error            { return nil }
func (m *mockGraphStore) InsertEdge(e *model.Edge) error            { return nil }
func (m *mockGraphStore) BulkInsertNodes(nodes []model.Node) (int, error) {
	for i := range nodes {
		m.nodes = append(m.nodes, &nodes[i])
	}
	return len(nodes), nil
}
func (m *mockGraphStore) BulkInsertEdges(edges []model.Edge) (int, error) {
	for i := range edges {
		m.edges = append(m.edges, &edges[i])
	}
	return len(edges), nil
}
func (m *mockGraphStore) BulkUpsertNodes(nodes []model.Node) (int, error) {
	for i := range nodes {
		m.nodes = append(m.nodes, &nodes[i])
	}
	return len(nodes), nil
}
func (m *mockGraphStore) BulkUpsertEdges(edges []model.Edge) (int, error) {
	for i := range edges {
		m.edges = append(m.edges, &edges[i])
	}
	return len(edges), nil
}
func (m *mockGraphStore) Search1Hop(nodeID string, relation string, limit int) ([]model.HopResult, error) {
	return nil, nil
}
func (m *mockGraphStore) Search2Hop(nodeID string, relation string, limit int) ([]model.HopResult, error) {
	return nil, nil
}
func (m *mockGraphStore) Stats() (*model.GraphStats, error) { return nil, nil }
func (m *mockGraphStore) Close() error                       { return nil }
func (m *mockGraphStore) GetWatermark(source, resourceID string) (string, error) {
	return "", nil
}
func (m *mockGraphStore) SetWatermark(source, resourceID, watermark string) error {
	return nil
}
func (m *mockGraphStore) DeleteNode(nodeID string) error { return nil }

type mockVectorStore struct {
	chunks    []*model.Chunk
	embedCalls int32
}

func (m *mockVectorStore) Search(query string, topK int) ([]model.SearchResult, error) {
	return nil, nil
}

func (m *mockVectorStore) SearchByEmbedding(emb []float32, topK int) ([]model.SearchResult, error) {
	return nil, nil
}

func (m *mockVectorStore) Upsert(c *model.Chunk) error {
	m.chunks = append(m.chunks, c)
	return nil
}

func (m *mockVectorStore) UpsertWithHash(c *model.Chunk) (bool, error) {
	c.ContentHash = model.ContentHash(c.Content)
	m.chunks = append(m.chunks, c)
	return true, nil
}

func (m *mockVectorStore) HasMatchingHash(chunkID, hash string) bool {
	return false // always embed in mock
}

func (m *mockVectorStore) MarkSeen(chunkIDs []string, token string) error {
	return nil
}

func (m *mockVectorStore) SweepUnseen(source, token string) (int, error) {
	return 0, nil
}

func (m *mockVectorStore) Embed(texts []string) ([][]float32, error) {
	atomic.AddInt32(&m.embedCalls, 1)
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = make([]float32, 8) // dummy 8-dim embedding
		result[i][0] = float32(i)
	}
	return result, nil
}

func (m *mockVectorStore) EmbedQuery(text string) ([]float32, error) {
	atomic.AddInt32(&m.embedCalls, 1)
	result := make([]float32, 8) // dummy 8-dim embedding
	result[0] = 1.0
	return result, nil
}

func (m *mockVectorStore) Close() error { return nil }
func (m *mockVectorStore) SetChunkStatus(chunkID, status string) error { return nil }
func (m *mockVectorStore) GetChunksByStatus(status string, limit int) ([]string, error) {
	return nil, nil
}
func (m *mockVectorStore) GetChunkContent(chunkID string) (string, error) {
	return "", nil
}

// --- Mock NER extractor ---

type mockExtractor struct {
	called int32
}

func (m *mockExtractor) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	atomic.AddInt32(&m.called, 1)
	// Return a simple entity from the text
	nodes := []model.Node{
		{NodeID: "ner-" + source, EntityType: "concept", Description: text[:min(20, len(text))], Source: source},
	}
	edges := []model.Edge{
		{EdgeID: "edge-1", SourceID: "ner-" + source, TargetID: "target", Relation: "related_to"},
	}
	return nodes, edges, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// --- Tests ---

func TestProcessChunks_BothPathsRun(t *testing.T) {
	gs := &mockGraphStore{}
	vs := &mockVectorStore{}
	ner := &mockExtractor{}
	chunker := chunk.NewSlackChunker()

	pipeline := NewIngestPipeline(gs, vs, ner, chunker, DefaultPipelineConfig())

	testChunks := []model.Chunk{
		{ChunkID: "c1", SourceNodeID: "n1", Source: "slack", SourceURI: "uri1", Content: "로봇축구 대회 준비", DocID: "d1", ChunkIndex: 0},
		{ChunkID: "c2", SourceNodeID: "n2", Source: "slack", SourceURI: "uri2", Content: "비전 리팩토링 작업", DocID: "d2", ChunkIndex: 0},
	}

	vdbCount, nodeCount, _, err := pipeline.ProcessChunks(context.Background(), testChunks)
	if err != nil {
		t.Fatalf("ProcessChunks failed: %v", err)
	}

	// VDB path: both chunks upserted
	if vdbCount != 2 {
		t.Errorf("VDB upserted = %d, want 2", vdbCount)
	}

	// KG path: NER extracted entities upserted
	if nodeCount == 0 {
		t.Error("expected NER nodes to be upserted, got 0")
	}
	// Note: co-occurrence edges require 2+ entities per chunk.
	// mockExtractor returns 1 entity per chunk, so edges=0 is expected.
	// If mock returned 2+ entities, co-occurrence edges would be > 0.

	// NER was called for each chunk
	if atomic.LoadInt32(&ner.called) != 2 {
		t.Errorf("NER called %d times, want 2", atomic.LoadInt32(&ner.called))
	}

	// Embed was called at least once
	if atomic.LoadInt32(&vs.embedCalls) == 0 {
		t.Error("Embed was never called")
	}
}

func TestProcessChunks_EmptyInput_NoOps(t *testing.T) {
	gs := &mockGraphStore{}
	vs := &mockVectorStore{}
	ner := &mockExtractor{}
	chunker := chunk.NewSlackChunker()

	pipeline := NewIngestPipeline(gs, vs, ner, chunker, DefaultPipelineConfig())

	vdbCount, nodeCount, edgeCount, err := pipeline.ProcessChunks(context.Background(), nil)
	if err != nil {
		t.Fatalf("ProcessChunks nil: %v", err)
	}
	if vdbCount != 0 || nodeCount != 0 || edgeCount != 0 {
		t.Errorf("empty input: vdb=%d nodes=%d edges=%d, want all 0", vdbCount, nodeCount, edgeCount)
	}
}

func TestProcessChunks_NoVectorStore_SkipsVDB(t *testing.T) {
	gs := &mockGraphStore{}
	ner := &mockExtractor{}
	chunker := chunk.NewSlackChunker()

	pipeline := NewIngestPipeline(gs, nil, ner, chunker, DefaultPipelineConfig())

	testChunks := []model.Chunk{
		{ChunkID: "c1", SourceNodeID: "n1", Source: "slack", Content: "test content", DocID: "d1"},
	}

	vdbCount, _, _, err := pipeline.ProcessChunks(context.Background(), testChunks)
	if err != nil {
		t.Fatalf("ProcessChunks no VS: %v", err)
	}
	if vdbCount != 0 {
		t.Errorf("no VectorStore: VDB upserted = %d, want 0", vdbCount)
	}
}

func TestProcessChunks_NoNER_SkipsKG(t *testing.T) {
	vs := &mockVectorStore{}
	gs := &mockGraphStore{}
	chunker := chunk.NewSlackChunker()

	pipeline := NewIngestPipeline(gs, vs, nil, chunker, DefaultPipelineConfig())

	testChunks := []model.Chunk{
		{ChunkID: "c1", SourceNodeID: "n1", Source: "slack", Content: "test content", DocID: "d1"},
	}

	_, nodeCount, edgeCount, err := pipeline.ProcessChunks(context.Background(), testChunks)
	if err != nil {
		t.Fatalf("ProcessChunks no NER: %v", err)
	}
	if nodeCount != 0 || edgeCount != 0 {
		t.Errorf("no NER: nodes=%d edges=%d, want both 0", nodeCount, edgeCount)
	}
}

func TestUpsertStructuredNodes_DirectKGUpsert(t *testing.T) {
	gs := &mockGraphStore{}
	vs := &mockVectorStore{}

	pipeline := NewIngestPipeline(gs, vs, nil, nil, DefaultPipelineConfig())

	nodes := []model.Node{
		{NodeID: "team-1", EntityType: "team", Description: "SW2", Source: "linear"},
		{NodeID: "user-1", EntityType: "person", Description: "유현", Source: "linear"},
	}
	edges := []model.Edge{
		{EdgeID: "e1", SourceID: "team-1", TargetID: "user-1", Relation: "has_member"},
	}

	nCount, eCount, err := pipeline.UpsertStructuredNodes(context.Background(), nodes, edges)
	if err != nil {
		t.Fatalf("UpsertStructuredNodes: %v", err)
	}
	if nCount != 2 {
		t.Errorf("nodes upserted = %d, want 2", nCount)
	}
	if eCount != 1 {
		t.Errorf("edges upserted = %d, want 1", eCount)
	}
}

func TestProcessChunks_ChunkSourceURI_PreservedInVDB(t *testing.T) {
	vs := &mockVectorStore{}
	gs := &mockGraphStore{}
	ner := &mockExtractor{}
	chunker := chunk.NewSlackChunker()

	pipeline := NewIngestPipeline(gs, vs, ner, chunker, DefaultPipelineConfig())

	testChunks := []model.Chunk{
		{ChunkID: "c1", SourceNodeID: "n1", Source: "slack", SourceURI: "https://slack.com/ch/sw2/msg1", Content: "test", DocID: "d1"},
	}

	_, _, _, err := pipeline.ProcessChunks(context.Background(), testChunks)
	if err != nil {
		t.Fatalf("ProcessChunks: %v", err)
	}

	// Verify stored chunk has source_uri
	if len(vs.chunks) != 1 {
		t.Fatalf("expected 1 chunk stored, got %d", len(vs.chunks))
	}
	if vs.chunks[0].SourceURI != "https://slack.com/ch/sw2/msg1" {
		t.Errorf("stored SourceURI = %q, want https://slack.com/ch/sw2/msg1", vs.chunks[0].SourceURI)
	}
}
