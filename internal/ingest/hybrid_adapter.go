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
// If a resolver is set, extracted entity names are normalized to canonical IDs
// before being upserted, preventing duplicate nodes for the same entity.
type HybridEntityRelationAdapter struct {
	hybrid   *extract.HybridExtractor
	resolver *EntityResolver
}

// NewHybridEntityRelationAdapter creates an adapter for NER+LLM hybrid extraction.
func NewHybridEntityRelationAdapter(hybrid *extract.HybridExtractor) *HybridEntityRelationAdapter {
	return &HybridEntityRelationAdapter{hybrid: hybrid}
}

// SetResolver sets the entity resolver for name normalization.
func (a *HybridEntityRelationAdapter) SetResolver(r *EntityResolver) {
	a.resolver = r
}

// Extract runs NER+LLM hybrid extraction and returns nodes + edges.
// Implements ingest.Extractor.
func (a *HybridEntityRelationAdapter) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	result, err := a.hybrid.ExtractEntitiesAndRelations(text)
	if err != nil {
		return nil, nil, fmt.Errorf("hybrid extract: %w", err)
	}

	// Convert entities → nodes (with resolver applied)
	nodes := make([]model.Node, 0, len(result.Entities))
	for _, e := range result.Entities {
		nodeID := e.Name
		entityType := e.Type

		// Apply resolver: normalize name → canonical UUID, override type
		if a.resolver != nil {
			if canonical, ok := a.resolver.Resolve(e.Name); ok {
				nodeID = canonical
			}
			if newType, ok := a.resolver.ResolveType(e.Name, e.Type); ok {
				entityType = newType
			}
		}

		nodes = append(nodes, model.Node{
			NodeID:      nodeID,
			EntityType:  entityType,
			Description: e.Description,
			Source:      source,
			Confidence:  e.Confidence,
			Rank:        "normal",
			CreatedBy:   e.Source, // "llm" or "ner"
		})
	}

	// Convert relations → edges (with resolver applied)
	edges := make([]model.Edge, 0, len(result.Relations))
	for _, r := range result.Relations {
		subjID := r.Subject
		objID := r.Object

		// Apply resolver to source/target
		if a.resolver != nil {
			if canonical, ok := a.resolver.Resolve(r.Subject); ok {
				subjID = canonical
			}
			if canonical, ok := a.resolver.Resolve(r.Object); ok {
				objID = canonical
			}
		}

		edges = append(edges, model.Edge{
			EdgeID:     fmt.Sprintf("%s|%s|%s", subjID, r.Predicate, objID),
			SourceID:   subjID,
			TargetID:   objID,
			Relation:   r.Predicate,
			Confidence: r.Confidence,
			Source:     source,
			Rank:       "normal",
			CreatedBy:  "llm",
		})
	}

	return nodes, edges, nil
}
