package query

import (
	"testing"
)

func TestKeywordSearch_Basic(t *testing.T) {
	gs := newTestGraphStore(t)

	// vdb table is auto-created by ensureSchema (created_at TIMESTAMP)

	// Insert test chunks
	_, err := gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, doc_id, chunk_index) VALUES
		('chunk-1', 'node-1', 'doc-a', 'Autonomous robots can clean floors efficiently', 'doc-a', 0),
		('chunk-2', 'node-2', 'doc-a', 'Machine learning improves over time with data', 'doc-a', 1),
		('chunk-3', 'node-3', 'doc-b', 'The weather is sunny today', 'doc-b', 0)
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
		chunkID, _ := r.Metadata["chunk_id"].(string)
		if chunkID == "chunk-1" {
			found = true
			if r.Source != "keyword" {
				t.Errorf("result source = %q, want %q", r.Source, "keyword")
			}
			if r.Score <= 0 {
				t.Errorf("BM25 score should be > 0, got %f", r.Score)
			}
			break
		}
	}
	if !found {
		t.Errorf("expected to find chunk-1 in keyword search results, got %d results", len(results))
	}
}

func TestKeywordSearch_BM25_Ranking(t *testing.T) {
	gs := newTestGraphStore(t)

	_, err := gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, doc_id, chunk_index) VALUES
		('chunk-relevant', 'node-1', 'doc-a', 'robots robots robots cleaning floors with autonomous robots', 'doc-a', 0),
		('chunk-less', 'node-2', 'doc-a', 'a brief mention of robots in passing', 'doc-a', 1),
		('chunk-irrelevant', 'node-3', 'doc-b', 'the weather is sunny today', 'doc-b', 0)
	`)
	if err != nil {
		t.Fatalf("insert vdb data: %v", err)
	}

	results, err := KeywordSearch(gs, "robots", 10)
	if err != nil {
		t.Fatalf("KeywordSearch: %v", err)
	}
	if len(results) < 2 {
		t.Fatalf("expected 2+ results, got %d", len(results))
	}

	// chunk-relevant (4 occurrences) should rank higher than chunk-less (1 occurrence)
	chunkRelevantScore := -1.0
	chunkLessScore := -1.0
	for _, r := range results {
		chunkID, _ := r.Metadata["chunk_id"].(string)
		if chunkID == "chunk-relevant" {
			chunkRelevantScore = r.Score
		}
		if chunkID == "chunk-less" {
			chunkLessScore = r.Score
		}
	}
	if chunkRelevantScore <= 0 || chunkLessScore <= 0 {
		t.Fatalf("both scores should be > 0: relevant=%f less=%f", chunkRelevantScore, chunkLessScore)
	}
	if chunkRelevantScore <= chunkLessScore {
		t.Errorf("chunk-relevant (tf=4) should score higher than chunk-less (tf=1): %f vs %f",
			chunkRelevantScore, chunkLessScore)
	}
}

func TestKeywordSearch_NoResult(t *testing.T) {
	gs := newTestGraphStore(t)

	// vdb table is auto-created by ensureSchema (created_at TIMESTAMP)

	// Insert data that won't match
	_, err := gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, doc_id, chunk_index) VALUES
		('chunk-x', 'node-x', 'doc-z', 'Completely unrelated content about cooking', 'doc-z', 0)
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
