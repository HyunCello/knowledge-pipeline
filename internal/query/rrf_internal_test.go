package query

import (
	"math"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func TestRRF_SingleList(t *testing.T) {
	lists := [][]model.SearchResult{
		{
			{DocID: "a", Content: "alpha", Score: 0.9, Source: "graph", Metadata: map[string]any{}},
			{DocID: "b", Content: "beta", Score: 0.7, Source: "graph", Metadata: map[string]any{}},
		},
	}

	results := RRFMerge(lists, 60)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	// With a single list, the RRF order should follow the original ranking
	if results[0].DocID != "a" {
		t.Errorf("first result DocID = %q, want %q", results[0].DocID, "a")
	}
	if results[1].DocID != "b" {
		t.Errorf("second result DocID = %q, want %q", results[1].DocID, "b")
	}
}

func TestRRF_MultipleLists(t *testing.T) {
	lists := [][]model.SearchResult{
		// graph results
		{
			{DocID: "x", Content: "graph-first", Score: 0.9, Source: "graph", Metadata: map[string]any{}},
			{DocID: "y", Content: "graph-second", Score: 0.7, Source: "graph", Metadata: map[string]any{}},
		},
		// vector results
		{
			{DocID: "y", Content: "vector-first", Score: 0.95, Source: "vector", Metadata: map[string]any{}},
			{DocID: "z", Content: "vector-second", Score: 0.8, Source: "vector", Metadata: map[string]any{}},
		},
		// keyword results
		{
			{DocID: "z", Content: "keyword-first", Score: 1.0, Source: "keyword", Metadata: map[string]any{}},
		},
	}

	results := RRFMerge(lists, 60)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// "y" appears in both graph (rank 1) and vector (rank 0), so it should rank highest
	// graph weight=0.25, rank=1: 0.25/(60+1+1) = 0.25/62
	// vector weight=0.25, rank=0: 0.25/(60+0+1) = 0.25/61
	// total for y ≈ 0.25/62 + 0.25/61
	//
	// "z" appears in vector (rank 1) and keyword (rank 0):
	// vector weight=0.25, rank=1: 0.25/62
	// keyword weight=0.15, rank=0: 0.15/61
	// total for z ≈ 0.25/62 + 0.15/61
	//
	// "x" appears only in graph (rank 0):
	// graph weight=0.25, rank=0: 0.25/61
	//
	// y > z > x
	if results[0].DocID != "y" {
		t.Errorf("top result DocID = %q, want %q (should have highest RRF score)", results[0].DocID, "y")
	}

	// Verify scores are descending
	for i := 1; i < len(results); i++ {
		if results[i].Score > results[i-1].Score {
			t.Errorf("results not sorted by score descending: [%d]=%.6f > [%d]=%.6f", i, results[i].Score, i-1, results[i-1].Score)
		}
	}
}

func TestRRF_Weighted(t *testing.T) {
	// Verify that source weights are applied correctly.
	// A document appearing only in keyword should score lower than one in graph at same rank.
	// Current weights: graph=0.25, vector=0.25, keyword=0.15, temporal=0.35
	lists := [][]model.SearchResult{
		// graph: doc "g" at rank 0
		{
			{DocID: "g", Content: "graph-only", Score: 0.9, Source: "graph", Metadata: map[string]any{}},
		},
		// keyword: doc "k" at rank 0
		{
			{DocID: "k", Content: "keyword-only", Score: 1.0, Source: "keyword", Metadata: map[string]any{}},
		},
	}

	results := RRFMerge(lists, 60)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	// Both at rank 0, k=60: graph RRF = 0.25/61, keyword RRF = 0.15/61
	// graph should score higher than keyword
	graphScore := -1.0
	keywordScore := -1.0
	for _, r := range results {
		if r.DocID == "g" {
			graphScore = r.Score
		}
		if r.DocID == "k" {
			keywordScore = r.Score
		}
	}

	if graphScore <= keywordScore {
		t.Errorf("graph score (%.6f) should be > keyword score (%.6f)", graphScore, keywordScore)
	}

	// Verify exact values
	expectedGraph := 0.25 / float64(60+0+1)
	expectedKeyword := 0.15 / float64(60+0+1)
	if math.Abs(graphScore-expectedGraph) > 1e-9 {
		t.Errorf("graph RRF score = %.10f, want %.10f", graphScore, expectedGraph)
	}
	if math.Abs(keywordScore-expectedKeyword) > 1e-9 {
		t.Errorf("keyword RRF score = %.10f, want %.10f", keywordScore, expectedKeyword)
	}
}

func TestRRF_EmptyInput(t *testing.T) {
	// Empty list of lists
	results := RRFMerge(nil, 60)
	if len(results) != 0 {
		t.Errorf("expected 0 results for nil input, got %d", len(results))
	}

	// Empty inner lists
	results = RRFMerge([][]model.SearchResult{{}, {}}, 60)
	if len(results) != 0 {
		t.Errorf("expected 0 results for empty inner lists, got %d", len(results))
	}

	// k <= 0 should default to 60
	results = RRFMerge([][]model.SearchResult{
		{
			{DocID: "a", Content: "test", Score: 0.5, Source: "graph", Metadata: map[string]any{}},
		},
	}, 0)
	if len(results) != 1 {
		t.Errorf("expected 1 result with k=0 defaulting to 60, got %d", len(results))
	}
}
