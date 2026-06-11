package query

import (
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func TestQueryPipeline_Integration(t *testing.T) {
	gs := newTestGraphStore(t)

	// Insert test nodes
	nodes := []struct {
		id, entityType, description, source string
	}{
		{"robot-1", "Robot", "Autonomous cleaning robot", "test"},
		{"sensor-1", "Sensor", "Temperature sensor device", "test"},
		{"ai-1", "Technology", "AI control system", "test"},
	}
	for _, n := range nodes {
		node := testNode(n.id, n.entityType, n.description, n.source)
		_, err := gs.UpsertNode(node)
		if err != nil {
			t.Fatalf("UpsertNode(%s): %v", n.id, err)
		}
	}

	// Insert an edge between robot-1 and sensor-1
	edge := testEdge("edge-1", "robot-1", "sensor-1", "uses")
	edge.Description = "Robot uses sensor"
	edge.Weight = 0.9
	_, err := gs.UpsertEdge(edge)
	if err != nil {
		t.Fatalf("UpsertEdge: %v", err)
	}

	// Create vdb table with the actual schema
	_, err = gs.DB().Exec(`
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

	_, err = gs.DB().Exec(`
		INSERT INTO vdb (chunk_id, source_node_id, source, content, created_at, doc_id, chunk_index) VALUES
		('chunk-1', 'robot-1', 'doc-a', 'Autonomous robots can navigate using temperature sensors', 100, 'doc-a', 0),
		('chunk-2', 'ai-1', 'doc-b', 'The solar system has eight planets', 101, 'doc-b', 0)
	`)
	if err != nil {
		t.Fatalf("insert vdb data: %v", err)
	}

	// Create pipeline (ModeGraph — only graph+keyword, no vector)
	pipeline := NewQueryPipeline(gs, nil, ModeGraph)

	// Use SearchGraphOnly + SearchKeywordOnly and RRF merge manually
	graphResults, graphErr := pipeline.SearchGraphOnly("robot sensor", 10)
	if graphErr != nil {
		t.Fatalf("SearchGraphOnly: %v", graphErr)
	}

	keywordResults, keywordErr := pipeline.SearchKeywordOnly("robot sensor", 10)
	if keywordErr != nil {
		t.Fatalf("SearchKeywordOnly: %v", keywordErr)
	}

	// Verify graph results were found
	if len(graphResults) == 0 {
		t.Error("expected graph search results, got 0")
	}
	foundRobot := false
	for _, r := range graphResults {
		if r.DocID == "robot-1" {
			foundRobot = true
			if r.Source != "graph" {
				t.Errorf("graph result source = %q, want %q", r.Source, "graph")
			}
		}
	}
	if !foundRobot {
		t.Error("expected to find robot-1 in graph results")
	}

	// Verify keyword results were found
	if len(keywordResults) == 0 {
		t.Error("expected keyword search results, got 0")
	}
	foundChunk := false
	for _, r := range keywordResults {
		if r.DocID == "chunk-1" {
			foundChunk = true
			if r.Source != "keyword" {
				t.Errorf("keyword result source = %q, want %q", r.Source, "keyword")
			}
		}
	}
	if !foundChunk {
		t.Error("expected to find chunk-1 in keyword results")
	}

	// Verify RRF merge works with graph+keyword results
	merged := RRFMerge([][]model.SearchResult{graphResults, keywordResults}, 60)
	if len(merged) == 0 {
		t.Error("expected merged results from RRF")
	}
	// Merged results should have more entries than either individual list
	if len(merged) < 2 {
		t.Errorf("expected at least 2 merged results, got %d", len(merged))
	}
}

func TestQueryPipeline_EmptyDB(t *testing.T) {
	gs := newTestGraphStore(t)

	// Create vdb table (empty) with the actual schema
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

	pipeline := NewQueryPipeline(gs, nil, ModeGraph)

	result, err := pipeline.Search("nonexistent query", 10)
	if err != nil {
		t.Fatalf("pipeline Search on empty DB: %v", err)
	}

	if result == nil {
		t.Fatal("expected non-nil QueryResult even on empty DB")
	}

	if len(result.SearchResults) != 0 {
		t.Errorf("expected 0 search results on empty DB, got %d", len(result.SearchResults))
	}

	if result.KGCount != 0 {
		t.Errorf("expected KGCount=0 on empty DB, got %d", result.KGCount)
	}
}
