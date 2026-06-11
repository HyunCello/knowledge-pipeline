package query_test

import (
	"testing"

	"github.com/hyuncello/kg/internal/query"
)

func TestNewQueryPipeline(t *testing.T) {
	// NewQueryPipeline with nil stores — should not panic
	p := query.NewQueryPipeline(nil, nil, query.ModeAll)
	if p == nil {
		t.Fatal("NewQueryPipeline returned nil")
	}
	if p.Mode != query.ModeAll {
		t.Errorf("Mode = %q, want %q", p.Mode, query.ModeAll)
	}
}

func TestNewQueryPipelineModes(t *testing.T) {
	modes := []query.PipelineMode{query.ModeAll, query.ModeGraph, query.ModeVector, query.ModeKeyword}
	for _, mode := range modes {
		p := query.NewQueryPipeline(nil, nil, mode)
		if p.Mode != mode {
			t.Errorf("Mode = %q, want %q", p.Mode, mode)
		}
	}
}

func TestSearchWithDuckDB(t *testing.T) {
	t.Skip("DuckDB not available in test environment")
}
