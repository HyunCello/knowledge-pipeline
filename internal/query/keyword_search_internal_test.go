package query

import (
	"testing"
)

func TestKeywordSearch_Basic(t *testing.T) {
	gs := newTestGraphStore(t)

	// Create vdb table with the actual schema
	_, err := gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id        VARCHAR PRIMARY KEY,
			source_node_id  VARCHAR,
			source          VARCHAR,
			content         TEXT,
			embedding       FLOAT[1024],
			created_at      BIGINT,
			doc_id          VARCHAR,
			chunk_index     INTEGER
		)
	`)
	if err != nil {
		t.Fatalf("create vdb table: %v", err)
	}

	// Insert test chunks
	_, err = gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, created_at, doc_id, chunk_index) VALUES
		('chunk-1', 'node-1', 'doc-a', 'Autonomous robots can clean floors efficiently', 100, 'doc-a', 0),
		('chunk-2', 'node-2', 'doc-a', 'Machine learning improves over time with data', 101, 'doc-a', 1),
		('chunk-3', 'node-3', 'doc-b', 'The weather is sunny today', 102, 'doc-b', 0)
	`)
	if err != nil {
		t.Fatalf("insert vdb data: %v", err)
	}

	results, err := KeywordSearch(gs, "robots cleaning", 10)
	if err != nil {
		t.Fatalf("KeywordSearch: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected keyword search results, got 0")
	}

	// Should find chunk-1 which contains "robots"
	found := false
	for _, r := range results {
		if r.DocID == "chunk-1" {
			found = true
			if r.Source != "keyword" {
				t.Errorf("result source = %q, want %q", r.Source, "keyword")
			}
			break
		}
	}
	if !found {
		t.Errorf("expected to find chunk-1 in keyword search results, got %d results", len(results))
	}
}

func TestKeywordSearch_NoResult(t *testing.T) {
	gs := newTestGraphStore(t)

	// Create vdb table with the actual schema
	_, err := gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id        VARCHAR PRIMARY KEY,
			source_node_id  VARCHAR,
			source          VARCHAR,
			content         TEXT,
			embedding       FLOAT[1024],
			created_at      BIGINT,
			doc_id          VARCHAR,
			chunk_index     INTEGER
		)
	`)
	if err != nil {
		t.Fatalf("create vdb table: %v", err)
	}

	// Insert data that won't match
	_, err = gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, created_at, doc_id, chunk_index) VALUES
		('chunk-x', 'node-x', 'doc-z', 'Completely unrelated content about cooking', 200, 'doc-z', 0)
	`)
	if err != nil {
		t.Fatalf("insert vdb data: %v", err)
	}

	results, err := KeywordSearch(gs, "quantum entanglement", 10)
	if err != nil {
		t.Fatalf("KeywordSearch: %v", err)
	}

	if len(results) != 0 {
		t.Errorf("expected 0 results for non-matching query, got %d", len(results))
	}
}
