package ingest

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hyuncello/kg/internal/extract"
	"github.com/hyuncello/kg/internal/model"
)

// isKoreanName checks if a string contains Korean characters.
func isKoreanName(s string) bool {
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 { // Hangul Syllables
			return true
		}
		if r >= 0x1100 && r <= 0x11FF { // Hangul Jamo
			return true
		}
	}
	return false
}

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
	return a.ExtractWithContext(ctx, text, source, nil)
}

// ExtractWithContext runs hybrid extraction with a ResolveContext for 4-tier resolution.
func (a *HybridEntityRelationAdapter) ExtractWithContext(ctx context.Context, text string, source string, resolveCtx *ResolveContext) ([]model.Node, []model.Edge, error) {
	result, err := a.hybrid.ExtractEntitiesAndRelations(text)
	if err != nil {
		return nil, nil, fmt.Errorf("hybrid extract: %w", err)
	}

	// Convert entities → nodes (with resolver applied)
	// Strip honorifics from ALL entity names (not just person) — proper_noun에도 "병서샘" 같은 게 섞임
	nodes := make([]model.Node, 0, len(result.Entities))
	for _, e := range result.Entities {
		entityName := e.Name
		entityType := e.Type

		// Strip honorifics from ALL types, not just person
		if a.resolver != nil && a.resolver.Normalizer() != nil {
			stripped := a.resolver.Normalizer().StripHonorifics(entityName)
			if stripped != entityName {
				log.Printf("[adapter] stripped honorific: %q → %q (type=%s)", entityName, stripped, entityType)
				entityName = stripped
			}
		}

		// Strip suffixes from person names: "의진이" → "의진", "천영훈 연구원" → "천영훈"
		if entityType == "person" && a.resolver != nil && a.resolver.Normalizer() != nil {
			cleaned := cleanPersonName(entityName, a.resolver.Normalizer())
			if cleaned != entityName {
				log.Printf("[adapter] cleaned person name: %q → %q", entityName, cleaned)
				entityName = cleaned
			}
		}

		nodeID := entityName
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
			canonical, ok, assurance := a.resolver.ResolveWithContext(entityName, entityCtx)
			if ok {
				nodeID = canonical
				sourceURI = a.resolver.lookupURIByCanonical(canonical)
			} else if entityType == "person" {
				log.Printf("[adapter] unresolved person: %q (type=%s, assurance=%d, source=%s, channel=%s)",
					entityName, entityType, assurance, source, func() string {
						if resolveCtx != nil {
							return resolveCtx.ChannelName
						}
						return ""
					}())
			}
			if newType, ok := a.resolver.ResolveType(entityName, e.Type); ok {
				entityType = newType
			}
		}

		nodes = append(nodes, model.Node{
			NodeID:      nodeID,
			Name:        entityName,
			EntityType:  entityType,
			Description: e.Description,
			Source:      source,
			SourceURI:   sourceURI,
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
		// For edges, we don't know the entity type, so use the original ctx
		// (Tier 0/1 are exact match — no type gating needed there)
		if a.resolver != nil {
			if canonical, ok, _ := a.resolver.ResolveWithContext(r.Subject, resolveCtx); ok {
				subjID = canonical
			}
			if canonical, ok, _ := a.resolver.ResolveWithContext(r.Object, resolveCtx); ok {
				objID = canonical
			}
		}

		// Skip self-loops (entity → same entity)
		if subjID == objID {
			log.Printf("[adapter] skipped self-loop: %q --[%s]--> %q", subjID, r.Predicate, objID)
			continue
		}

		// Normalize relation type
		relType := NormalizeRelation(r.Predicate)

		edges = append(edges, model.Edge{
			EdgeID:     fmt.Sprintf("%s|%s|%s", subjID, relType, objID),
			SourceID:   subjID,
			TargetID:   objID,
			Relation:   relType,
			Confidence: r.Confidence,
			Source:     source,
			Rank:       "normal",
			CreatedBy:  "llm",
		})
	}

	return nodes, edges, nil
}

// cleanPersonName removes common Korean suffixes from person names.
// "의진이" → "의진", "천영훈 연구원" → "천영훈", "영훈씨랑" → "영훈"
func cleanPersonName(name string, n *KoreanNameNormalizer) string {
	if name == "" || n == nil {
		return name
	}
	runes := []rune(name)
	if len(runes) < 2 {
		return name
	}

	// Suffixes to strip from person names (Korean)
	suffixes := []string{
		"연구원", "씨랑", "씨한테", "씨꺼", "씌", "이랑", "이",
	}
	for _, suffix := range suffixes {
		suffixRunes := []rune(suffix)
		if len(runes) <= len(suffixRunes) {
			continue
		}
		resultLen := len(runes) - len(suffixRunes)
		if resultLen < 2 {
			continue
		}
		match := true
		for i := 0; i < len(suffixRunes); i++ {
			if runes[len(runes)-len(suffixRunes)+i] != suffixRunes[i] {
				match = false
				break
			}
		}
		if match {
			return string(runes[:resultLen])
		}
	}

	// Strip trailing whitespace
	return strings.TrimSpace(name)
}
