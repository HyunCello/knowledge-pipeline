package ingest

import (
	"context"
	"fmt"

	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
)

// HybridEntityRelationAdapter wraps a HybridExtractor (NER+LLM) for
// single-pass entity+relation extraction with NER hints.
// One chunk = one LLM call + one local NER call.
type HybridEntityRelationAdapter struct {
	hybrid *extract.HybridExtractor
}

// NewHybridEntityRelationAdapter creates an adapter for NER+LLM hybrid extraction.
func NewHybridEntityRelationAdapter(hybrid *extract.HybridExtractor) *HybridEntityRelationAdapter {
	return &HybridEntityRelationAdapter{hybrid: hybrid}
}

// Extract runs NER+LLM hybrid extraction and returns nodes + edges.
// Implements ingest.Extractor.
func (a *HybridEntityRelationAdapter) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	result, err := a.hybrid.ExtractEntitiesAndRelations(text)
	if err != nil {
		return nil, nil, fmt.Errorf("hybrid extract: %w", err)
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
			CreatedBy:   e.Source, // "llm" or "ner"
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
