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
// Includes the `content` column which SearchByEmbedding queries.
func initVectorSchema(t *testing.T, store *DuckDBVectorStore) {
	t.Helper()

	ddl := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id   VARCHAR PRIMARY KEY,
			embedding  FLOAT[%d],
			metadata   VARCHAR,
			source     VARCHAR,
			content    VARCHAR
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
		ChunkID:   "chunk-1",
		Embedding: makeEmbedding(testVecDimension, 0.1),
		Metadata:  `{"doc": "test"}`,
		Source:    "unit-test",
	}

	err := store.Upsert(chunk)
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// Verify by direct query
	row := store.db.QueryRow("SELECT chunk_id, source, metadata FROM vdb WHERE chunk_id = $1", "chunk-1")
	var chunkID, source, metadata string
	if err := row.Scan(&chunkID, &source, &metadata); err != nil {
		t.Fatalf("query chunk: %v", err)
	}

	if chunkID != "chunk-1" {
		t.Errorf("chunkID = %q, want %q", chunkID, "chunk-1")
	}
	if source != "unit-test" {
		t.Errorf("source = %q, want %q", source, "unit-test")
	}

	// Note: DuckDB does not support array updates via ON CONFLICT.
	// To update an existing chunk, delete + re-insert is the workaround.
	_, err = store.db.Exec("DELETE FROM vdb WHERE chunk_id = $1", "chunk-1")
	if err != nil {
		t.Fatalf("delete before re-insert: %v", err)
	}

	chunk2 := &model.Chunk{
		ChunkID:   "chunk-1",
		Embedding: makeEmbedding(testVecDimension, 0.5),
		Metadata:  `{"doc": "updated"}`,
		Source:    "unit-test-v2",
	}
	err = store.Upsert(chunk2)
	if err != nil {
		t.Fatalf("Upsert after delete: %v", err)
	}

	row = store.db.QueryRow("SELECT source FROM vdb WHERE chunk_id = $1", "chunk-1")
	var source2 string
	if err := row.Scan(&source2); err != nil {
		t.Fatalf("query re-inserted chunk: %v", err)
	}
	if source2 != "unit-test-v2" {
		t.Errorf("after re-insert, source = %q, want %q", source2, "unit-test-v2")
	}
}

func TestDuckDBVectorStore_SearchByEmbedding(t *testing.T) {
	store := newTestVectorStore(t)

	// Insert chunks with embeddings that differ in the first element
	chunks := []*model.Chunk{
		{ChunkID: "c1", Embedding: makeEmbedding(testVecDimension, 1.0), Metadata: `{}`, Source: "s1"},
		{ChunkID: "c2", Embedding: makeEmbedding(testVecDimension, 0.0), Metadata: `{}`, Source: "s2"},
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
	if results[0].DocID != "c1" {
		t.Errorf("top result DocID = %q, want %q", results[0].DocID, "c1")
	}
}

func TestDuckDBVectorStore_DeleteChunk(t *testing.T) {
	store := newTestVectorStore(t)

	chunk := &model.Chunk{
		ChunkID:   "del-chunk",
		Embedding: makeEmbedding(testVecDimension, 0.1),
		Metadata:  `{}`,
		Source:    "test",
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
