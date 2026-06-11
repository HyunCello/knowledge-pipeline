package model

import "testing"

func TestQueryResultFields(t *testing.T) {
	qr := QueryResult{
		SearchResults: []SearchResult{
			{DocID: "doc-1", Content: "result 1", Score: 0.95, Source: "graph"},
			{DocID: "doc-2", Content: "result 2", Score: 0.85, Source: "vector"},
		},
		VectorCount:  1,
		KGCount:      1,
		KeywordCount: 0,
		SearchOnly:   true,
	}

	if len(qr.SearchResults) != 2 {
		t.Errorf("len(SearchResults) = %d, want 2", len(qr.SearchResults))
	}
	if qr.VectorCount != 1 {
		t.Errorf("VectorCount = %d, want 1", qr.VectorCount)
	}
	if qr.KGCount != 1 {
		t.Errorf("KGCount = %d, want 1", qr.KGCount)
	}
	if !qr.SearchOnly {
		t.Error("SearchOnly should be true")
	}
}

func TestSearchResultFields(t *testing.T) {
	sr := SearchResult{
		DocID:    "doc-1",
		Content:  "test content",
		Score:    0.9,
		Source:   "keyword",
		Metadata: map[string]any{"key": "value"},
	}

	if sr.DocID != "doc-1" {
		t.Errorf("DocID = %q, want %q", sr.DocID, "doc-1")
	}
	if sr.Score != 0.9 {
		t.Errorf("Score = %f, want 0.9", sr.Score)
	}
	if sr.Source != "keyword" {
		t.Errorf("Source = %q, want %q", sr.Source, "keyword")
	}
}

func TestGraphStatsFields(t *testing.T) {
	gs := GraphStats{
		Nodes: 100,
		Edges: 250,
		VDB:   50,
		SourceDist: map[string]map[string]int{
			"person": {"gliner": 80, "kiwi": 20},
		},
	}

	if gs.Nodes != 100 {
		t.Errorf("Nodes = %d, want 100", gs.Nodes)
	}
	if gs.Edges != 250 {
		t.Errorf("Edges = %d, want 250", gs.Edges)
	}
	if gs.VDB != 50 {
		t.Errorf("VDB = %d, want 50", gs.VDB)
	}
}

func TestHopResultFields(t *testing.T) {
	hr := HopResult{
		NodeID:       "node-1",
		Type:         "person",
		Description:  "Test node",
		Source:       "test",
		Confidence:   0.9,
		EdgeID:       "edge-1",
		EdgeSourceID: "node-1",
		EdgeTargetID: "node-2",
		Relation:     "related_to",
		Weight:       1.0,
		Hop:          1,
	}

	if hr.NodeID != "node-1" {
		t.Errorf("NodeID = %q, want %q", hr.NodeID, "node-1")
	}
	if hr.Hop != 1 {
		t.Errorf("Hop = %d, want 1", hr.Hop)
	}
}
