package ingest

import (
	"context"
	"fmt"

	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
)

// LLMEntityRelationAdapter wraps an LLMExtractor for single-pass entity+relation
// extraction (LightRAG-style). One chunk = one LLM call.
type LLMEntityRelationAdapter struct {
	llm *extract.LLMExtractor
}

// NewLLMEntityRelationAdapter creates an adapter for LLM-based KG extraction.
func NewLLMEntityRelationAdapter(llm *extract.LLMExtractor) *LLMEntityRelationAdapter {
	return &LLMEntityRelationAdapter{llm: llm}
}

// Extract runs single-pass entity+relation extraction and returns nodes + edges.
// Implements ingest.Extractor.
func (a *LLMEntityRelationAdapter) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	result, err := a.llm.ExtractEntitiesAndRelations(text)
	if err != nil {
		return nil, nil, fmt.Errorf("llm extract: %w", err)
	}

	// Convert entities → nodes
	nodes := make([]model.Node, 0, len(result.Entities))
	for _, e := range result.Entities {
		nodes = append(nodes, model.Node{
			NodeID:      e.Name,
			EntityType:  e.Type,
			Description: e.Description,
			Source:      source,
			Confidence:  e.Confidence,
			Rank:        "normal",
			CreatedBy:   "llm",
		})
	}

	// Convert relations → edges
	edges := make([]model.Edge, 0, len(result.Relations))
	for _, r := range result.Relations {
		edges = append(edges, model.Edge{
			EdgeID:     fmt.Sprintf("%s|%s|%s", r.Subject, r.Predicate, r.Object),
			SourceID:   r.Subject,
			TargetID:   r.Object,
			Relation:   r.Predicate,
			Confidence: r.Confidence,
			Source:     source,
			Rank:       "normal",
			CreatedBy:  "llm",
		})
	}

	return nodes, edges, nil
}
