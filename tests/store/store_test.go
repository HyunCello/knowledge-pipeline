package store_test

import (
	"testing"

	"github.com/hyuncello/kg/internal/store"
	"github.com/hyuncello/kg/internal/store/duckdb"
)

func TestNewDuckDBGraphStore(t *testing.T) {
	t.Skip("DuckDB not available in test environment")
	_, err := duckdb.NewGraphStore("test.duckdb")
	if err != nil {
		t.Fatalf("NewDuckDBGraphStore returned error: %v", err)
	}
}

func TestNewDuckDBVectorStore(t *testing.T) {
	t.Skip("DuckDB not available in test environment")
	_, err := duckdb.NewVectorStore("test.duckdb", "http://localhost:11434/v1", "test-model", "", 1024)
	if err != nil {
		t.Fatalf("NewDuckDBVectorStore returned error: %v", err)
	}
}

func TestGraphStoreInterface(t *testing.T) {
	// Verify DuckDBGraphStore implements GraphStore interface
	var _ store.GraphStore = (*duckdb.GraphStore)(nil)
}

func TestVectorStoreInterface(t *testing.T) {
	// Verify DuckDBVectorStore implements VectorStore interface
	var _ store.VectorStore = (*duckdb.VectorStore)(nil)
}
