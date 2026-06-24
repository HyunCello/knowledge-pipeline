package query

import (
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func TestMergeByParentWindow_SingleChunk_NoMerge(t *testing.T) {
	results := []model.SearchResult{
		{DocID: "doc-1", Content: "hello world", Score: 0.9, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c1", "chunk_index": 0}},
	}
	merged := mergeByParentWindow(results)
	if len(merged) != 1 {
		t.Fatalf("expected 1 result, got %d", len(merged))
	}
	if merged[0].Content != "hello world" {
		t.Errorf("content = %q, want %q", merged[0].Content, "hello world")
	}
}

func TestMergeByParentWindow_MultipleSubChunks_Merged(t *testing.T) {
	results := []model.SearchResult{
		{DocID: "parent-1", Content: "part one", Score: 0.8, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c1", "chunk_index": 0}},
		{DocID: "parent-1", Content: "part two", Score: 0.6, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c2", "chunk_index": 1}},
		{DocID: "parent-2", Content: "other doc", Score: 0.7, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c3", "chunk_index": 0}},
	}
	merged := mergeByParentWindow(results)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged results (parent-1 + parent-2), got %d", len(merged))
	}

	// parent-1 should have merged content in chunk_index order
	var parent1 *model.SearchResult
	for i := range merged {
		if merged[i].DocID == "parent-1" {
			parent1 = &merged[i]
			break
		}
	}
	if parent1 == nil {
		t.Fatal("parent-1 not found in merged results")
	}
	if parent1.Content != "part one\npart two" {
		t.Errorf("merged content = %q, want %q", parent1.Content, "part one\npart two")
	}
	// Score should be sum of sub-chunk scores
	if parent1.Score != 1.4 {
		t.Errorf("merged score = %f, want 1.4", parent1.Score)
	}
	// Metadata should have merged info
	mc, _ := parent1.Metadata["merged_count"].(int)
	if mc != 2 {
		t.Errorf("merged_count = %d, want 2", mc)
	}
}

func TestMergeByParentWindow_PreservesOrder(t *testing.T) {
	results := []model.SearchResult{
		{DocID: "doc-a", Content: "a", Score: 0.5, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c1", "chunk_index": 0}},
		{DocID: "doc-b", Content: "b", Score: 0.9, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c2", "chunk_index": 0}},
		{DocID: "doc-a", Content: "a2", Score: 0.3, Source: "vector",
			Metadata: map[string]any{"chunk_id": "c3", "chunk_index": 1}},
	}
	merged := mergeByParentWindow(results)
	if len(merged) != 2 {
		t.Fatalf("expected 2 results, got %d", len(merged))
	}
	// doc-a total = 0.8, doc-b total = 0.9 → doc-b should be first
	if merged[0].DocID != "doc-b" {
		t.Errorf("first result DocID = %q, want doc-b (higher score)", merged[0].DocID)
	}
}

func TestMergeByParentWindow_EmptyInput(t *testing.T) {
	merged := mergeByParentWindow(nil)
	if len(merged) != 0 {
		t.Errorf("expected 0 results for nil input, got %d", len(merged))
	}
}
