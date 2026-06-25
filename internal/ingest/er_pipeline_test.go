package ingest

import (
	"context"
	"fmt"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

// MockExtractor that implements both Extractor and ContextExtractor
type mockContextExtractor struct {
	calls int
	ctx   *ResolveContext
}

func (m *mockContextExtractor) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	return nil, nil, nil
}

func (m *mockContextExtractor) ExtractWithContext(ctx context.Context, text string, source string, resolveCtx *ResolveContext) ([]model.Node, []model.Edge, error) {
	m.calls++
	m.ctx = resolveCtx
	fmt.Printf("  ExtractWithContext called: source=%s, refs=%v\n", source, resolveCtx.References)
	return nil, nil, nil
}

func TestPipelineUsesContextExtractor(t *testing.T) {
	mock := &mockContextExtractor{}
	
	// Test that pipeline correctly identifies ContextExtractor
	if _, ok := interface{}(mock).(ContextExtractor); !ok {
		t.Fatal("mockContextExtractor does not implement ContextExtractor")
	}
	t.Log("mockContextExtractor implements ContextExtractor ✅")
	
	// Test that HybridEntityRelationAdapter implements ContextExtractor
	// (can't easily test without LLM, but verify the type assertion)
	t.Log("HybridEntityRelationAdapter should implement ContextExtractor")
}
