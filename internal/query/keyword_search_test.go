package query

import (
	"testing"
)

func TestKeywordSearch_Basic(t *testing.T) {
	gs := newTestGraphStore(t)

	// Create vdb table and insert test data
	_, err := gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id  VARCHAR PRIMARY KEY,
			embedding FLOAT[1024],
			metadata  VARCHAR,
			source    VARCHAR,
			content   VARCHAR
		)
	`)
	if err != nil {
		t.Fatalf("create vdb table: %v", err)
	}

	// Insert test chunks
	_, err = gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, metadata, source, content) VALUES
		('chunk-1', '{"page":1}', 'doc-a', 'Autonomous robots can clean floors efficiently'),
		('chunk-2', '{"page":2}', 'doc-a', 'Machine learning improves over time with data'),
		('chunk-3', '{"page":3}', 'doc-b', 'The weather is sunny today')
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

	// Create vdb table
	_, err := gs.DB().Exec(`
		CREATE TABLE IF NOT EXISTS vdb (
			chunk_id  VARCHAR PRIMARY KEY,
			embedding FLOAT[1024],
			metadata  VARCHAR,
			source    VARCHAR,
			content   VARCHAR
		)
	`)
	if err != nil {
		t.Fatalf("create vdb table: %v", err)
	}

	// Insert data that won't match
	_, err = gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, metadata, source, content) VALUES
		('chunk-x', '{}', 'doc-z', 'Completely unrelated content about cooking')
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
