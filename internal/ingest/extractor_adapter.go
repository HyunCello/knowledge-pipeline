package ingest

import (
	"context"
	"fmt"

	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
)

// LLMEntityRelationAdapter wraps an LLMExtractor for single-pass entity+relation
// extraction (LightRAG-style). One chunk = one LLM call.
// If a resolver is set, extracted entity names are normalized to canonical IDs
// before being upserted, preventing duplicate nodes for the same entity.
type LLMEntityRelationAdapter struct {
	llm      *extract.LLMExtractor
	resolver *EntityResolver
}

// NewLLMEntityRelationAdapter creates an adapter for LLM-based KG extraction.
func NewLLMEntityRelationAdapter(llm *extract.LLMExtractor) *LLMEntityRelationAdapter {
	return &LLMEntityRelationAdapter{llm: llm}
}

// SetResolver sets the entity resolver for name normalization.
func (a *LLMEntityRelationAdapter) SetResolver(r *EntityResolver) {
	a.resolver = r
}

// Extract runs single-pass entity+relation extraction and returns nodes + edges.
// Implements ingest.Extractor.
func (a *LLMEntityRelationAdapter) Extract(ctx context.Context, text string, source string) ([]model.Node, []model.Edge, error) {
	return a.ExtractWithContext(ctx, text, source, nil)
}

// ExtractWithContext runs extraction with a ResolveContext for 4-tier resolution.
func (a *LLMEntityRelationAdapter) ExtractWithContext(ctx context.Context, text string, source string, resolveCtx *ResolveContext) ([]model.Node, []model.Edge, error) {
	result, err := a.llm.ExtractEntitiesAndRelations(text)
	if err != nil {
		return nil, nil, fmt.Errorf("llm extract: %w", err)
	}

	// Convert entities → nodes (with resolver applied)
	nodes := make([]model.Node, 0, len(result.Entities))
	for _, e := range result.Entities {
		nodeID := e.Name
		entityType := e.Type
		sourceURI := ""

		// Build per-entity ResolveContext with EntityType for tier gating
		entityCtx := resolveCtx
		if resolveCtx != nil {
			entityCtx = &ResolveContext{
				Source:     resolveCtx.Source,
				SourceID:   resolveCtx.SourceID,
				References: resolveCtx.References,
				EntityType: e.Type,
			}
		}

		// Apply resolver: 4-tier resolution with context
		if a.resolver != nil {
			if canonical, ok, _ := a.resolver.ResolveWithContext(e.Name, entityCtx); ok {
				nodeID = canonical
				// Inherit source_uri from resolved entity
				sourceURI = a.resolver.lookupURIByCanonical(canonical)
			}
			if newType, ok := a.resolver.ResolveType(e.Name, e.Type); ok {
				entityType = newType
			}
		}

		nodes = append(nodes, model.Node{
			NodeID:      nodeID,
			Name:        e.Name,
			EntityType:  entityType,
			Description: e.Description,
			Source:      source,
			SourceURI:   sourceURI,
			Confidence:  e.Confidence,
			Rank:        "normal",
			CreatedBy:   "llm",
		})
	}

	// Convert relations → edges (with resolver applied)
	edges := make([]model.Edge, 0, len(result.Relations))
	for _, r := range result.Relations {
		subjID := r.Subject
		objID := r.Object

		// Apply resolver to source/target
		if a.resolver != nil {
			if canonical, ok, _ := a.resolver.ResolveWithContext(r.Subject, resolveCtx); ok {
				subjID = canonical
			}
			if canonical, ok, _ := a.resolver.ResolveWithContext(r.Object, resolveCtx); ok {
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
