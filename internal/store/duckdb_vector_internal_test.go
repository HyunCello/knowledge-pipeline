package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

// testVecDimension matches the hardcoded FLOAT[1024] in DuckDBVectorStore.Upsert.
const testVecDimension = 1024

// initVectorSchema creates the vdb table in the DuckDB database.
// Includes all columns matching the actual vdb table schema.
func initVectorSchema(t *testing.T, store *DuckDBVectorStore) {
	t.Helper()

	ddl := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id        VARCHAR PRIMARY KEY,
			source_node_id  VARCHAR,
			source          VARCHAR,
			source_uri      VARCHAR DEFAULT '',
			content         TEXT,
			embedding       FLOAT[%d],
			created_at      BIGINT,
			doc_id          VARCHAR,
			chunk_index     INTEGER
		)
	`, testVecDimension)

	_, err := store.db.Exec(ddl)
	if err != nil {
		t.Fatalf("create vdb table: %v", err)
	}
}

func newTestVectorStore(t *testing.T) *DuckDBVectorStore {
	t.Helper()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test_vector.duckdb")

	store, err := NewDuckDBVectorStore(dbPath, "", "", "", testVecDimension)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	initVectorSchema(t, store)
	return store
}

// makeEmbedding creates a float32 slice of the given dimension with a simple pattern.
func makeEmbedding(dimension int, seed float32) []float32 {
	emb := make([]float32, dimension)
	for i := range emb {
		if i == 0 {
			emb[i] = seed
		} else {
			emb[i] = 0.0
		}
	}
	return emb
}

func TestDuckDBVectorStore_UpsertAndGetChunk(t *testing.T) {
	store := newTestVectorStore(t)

	chunk := &model.Chunk{
		ChunkID:      "chunk-1",
		SourceNodeID: "node-1",
		Source:       "unit-test",
		Content:      "test content",
		Embedding:    makeEmbedding(testVecDimension, 0.1),
		CreatedAt:    1718000000,
		DocID:        "doc-1",
		ChunkIndex:   0,
	}

	err := store.Upsert(chunk)
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// Verify by direct query
	row := store.db.QueryRow("SELECT chunk_id, source, content, doc_id, chunk_index FROM vdb WHERE chunk_id = $1", "chunk-1")
	var chunkID, source, content, docID string
	var chunkIndex int
	if err := row.Scan(&chunkID, &source, &content, &docID, &chunkIndex); err != nil {
		t.Fatalf("query chunk: %v", err)
	}

	if chunkID != "chunk-1" {
		t.Errorf("chunkID = %q, want %q", chunkID, "chunk-1")
	}
	if source != "unit-test" {
		t.Errorf("source = %q, want %q", source, "unit-test")
	}
	if content != "test content" {
		t.Errorf("content = %q, want %q", content, "test content")
	}
	if docID != "doc-1" {
		t.Errorf("docID = %q, want %q", docID, "doc-1")
	}
	if chunkIndex != 0 {
		t.Errorf("chunkIndex = %d, want %d", chunkIndex, 0)
	}

	// Verify GetChunk
	got, err := store.GetChunk("chunk-1")
	if err != nil {
		t.Fatalf("GetChunk: %v", err)
	}
	if got.ChunkID != "chunk-1" {
		t.Errorf("GetChunk ChunkID = %q, want %q", got.ChunkID, "chunk-1")
	}
	if got.SourceNodeID != "node-1" {
		t.Errorf("GetChunk SourceNodeID = %q, want %q", got.SourceNodeID, "node-1")
	}
	if got.Content != "test content" {
		t.Errorf("GetChunk Content = %q, want %q", got.Content, "test content")
	}
	if got.DocID != "doc-1" {
		t.Errorf("GetChunk DocID = %q, want %q", got.DocID, "doc-1")
	}

	// Note: DuckDB does not support array updates via ON CONFLICT.
	// To update an existing chunk, delete + re-insert is the workaround.
	_, err = store.db.Exec("DELETE FROM vdb WHERE chunk_id = $1", "chunk-1")
	if err != nil {
		t.Fatalf("delete before re-insert: %v", err)
	}

	chunk2 := &model.Chunk{
		ChunkID:      "chunk-1",
		SourceNodeID: "node-2",
		Source:       "unit-test-v2",
		Content:      "updated content",
		Embedding:    makeEmbedding(testVecDimension, 0.5),
		CreatedAt:    1718000001,
		DocID:        "doc-2",
		ChunkIndex:   1,
	}
	err = store.Upsert(chunk2)
	if err != nil {
		t.Fatalf("Upsert after delete: %v", err)
	}

	row = store.db.QueryRow("SELECT source, doc_id FROM vdb WHERE chunk_id = $1", "chunk-1")
	var source2, docID2 string
	if err := row.Scan(&source2, &docID2); err != nil {
		t.Fatalf("query re-inserted chunk: %v", err)
	}
	if source2 != "unit-test-v2" {
		t.Errorf("after re-insert, source = %q, want %q", source2, "unit-test-v2")
	}
	if docID2 != "doc-2" {
		t.Errorf("after re-insert, docID = %q, want %q", docID2, "doc-2")
	}
}

func TestDuckDBVectorStore_SearchByEmbedding(t *testing.T) {
	store := newTestVectorStore(t)

	// Insert chunks with embeddings that differ in the first element
	chunks := []*model.Chunk{
		{ChunkID: "c1", SourceNodeID: "n1", Source: "s1", Content: "content 1", Embedding: makeEmbedding(testVecDimension, 1.0), CreatedAt: 100, DocID: "d1", ChunkIndex: 0},
		{ChunkID: "c2", SourceNodeID: "n2", Source: "s2", Content: "content 2", Embedding: makeEmbedding(testVecDimension, 0.0), CreatedAt: 101, DocID: "d2", ChunkIndex: 1},
	}
	// Set second chunk's first element to 0, second element to 1
	chunks[1].Embedding[0] = 0.0
	chunks[1].Embedding[1] = 1.0

	for _, c := range chunks {
		if err := store.Upsert(c); err != nil {
			t.Fatalf("Upsert(%s): %v", c.ChunkID, err)
		}
	}

	// Search with embedding close to c1 (first element ~1, rest 0)
	queryEmb := makeEmbedding(testVecDimension, 0.9)
	queryEmb[1] = 0.1

	results, err := store.SearchByEmbedding(queryEmb, 2)
	if err != nil {
		t.Fatalf("SearchByEmbedding: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected at least 1 search result")
	}

	// The top result should be c1 (closest to query embedding)
	if results[0].DocID != "d1" {
		t.Errorf("top result DocID = %q, want %q", results[0].DocID, "d1")
	}
	// Verify metadata has new fields
	if results[0].Metadata["chunk_id"] != "c1" {
		t.Errorf("top result metadata chunk_id = %v, want c1", results[0].Metadata["chunk_id"])
	}
}

func TestDuckDBVectorStore_DeleteChunk(t *testing.T) {
	store := newTestVectorStore(t)

	chunk := &model.Chunk{
		ChunkID:      "del-chunk",
		SourceNodeID: "n-del",
		Source:       "test",
		Content:      "to be deleted",
		Embedding:    makeEmbedding(testVecDimension, 0.1),
		CreatedAt:    200,
		DocID:        "d-del",
		ChunkIndex:   0,
	}
	if err := store.Upsert(chunk); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// Verify chunk exists
	var count int
	row := store.db.QueryRow("SELECT count(*) FROM vdb WHERE chunk_id = $1", "del-chunk")
	if err := row.Scan(&count); err != nil {
		t.Fatalf("count before delete: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected count=1 before delete, got %d", count)
	}

	// Delete the chunk
	_, err := store.db.Exec("DELETE FROM vdb WHERE chunk_id = $1", "del-chunk")
	if err != nil {
		t.Fatalf("delete chunk: %v", err)
	}

	// Verify chunk is gone
	row = store.db.QueryRow("SELECT count(*) FROM vdb WHERE chunk_id = $1", "del-chunk")
	if err := row.Scan(&count); err != nil {
		t.Fatalf("count after delete: %v", err)
	}
	if count != 0 {
		t.Errorf("expected count=0 after delete, got %d", count)
	}
}
