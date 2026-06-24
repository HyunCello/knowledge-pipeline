package ingest

import (
	"fmt"
	"strings"
	"sync"

	"github.com/hyuncello/kg/internal/model"
)

// EntityResolver normalizes entity names to canonical node IDs.
// It maintains an alias map built from structured data (e.g., Slack users)
// so that LLM-extracted names like "Kim Yu-hyun" or "U081FQT6ZB5" resolve
// to the same canonical UUID as "김유현".
type EntityResolver struct {
	mu       sync.RWMutex
	aliasMap map[string]string // alias (lowercase) → canonical node ID
	// reverseMap maps canonical node ID → preferred display name.
	// Used for mention text replacement (<@U...> → @name).
	reverseMap map[string]string
	// typeOverrides reclassifies entities by name (e.g., bot packages → artifact)
	typeOverrides map[string]string
}

// NewEntityResolver creates an empty resolver.
func NewEntityResolver() *EntityResolver {
	return &EntityResolver{
		aliasMap:      make(map[string]string),
		reverseMap:    make(map[string]string),
		typeOverrides: make(map[string]string),
	}
}

// RegisterAlias maps an alias string to a canonical node ID.
// Multiple aliases can point to the same canonical ID.
// All aliases are stored lowercase for case-insensitive matching.
// The first alias registered for a canonical ID becomes the display name
// in the reverse map (used for mention text replacement).
func (r *EntityResolver) RegisterAlias(alias, canonicalID string) {
	if alias == "" || canonicalID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(alias))
	r.aliasMap[key] = canonicalID
	// Set reverse map only if not already set (first registered name wins)
	if _, exists := r.reverseMap[canonicalID]; !exists {
		r.reverseMap[canonicalID] = alias // preserve original case
	}
}

// RegisterTypeOverride reclassifies an entity by name.
// e.g., RegisterTypeOverride("alice4_main", "artifact") changes a node
// that would be "person" to "artifact".
func (r *EntityResolver) RegisterTypeOverride(name, entityType string) {
	if name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.typeOverrides[strings.ToLower(strings.TrimSpace(name))] = entityType
}

// Resolve attempts to find a canonical node ID for a given name.
// Returns the canonical ID and true if found, or the original name and false.
func (r *EntityResolver) Resolve(name string) (string, bool) {
	if name == "" {
		return name, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	if canonical, ok := r.aliasMap[key]; ok {
		return canonical, true
	}
	return name, false
}

// ResolveType returns the overridden entity type for a name, if any.
// Returns the original type and false if no override exists.
func (r *EntityResolver) ResolveType(name, originalType string) (string, bool) {
	if name == "" {
		return originalType, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	if override, ok := r.typeOverrides[key]; ok {
		return override, true
	}
	return originalType, false
}

// ResolveNode applies alias resolution and type override to a node.
// Returns the potentially modified node and whether any change was made.
func (r *EntityResolver) ResolveNode(n *model.Node) (*model.Node, bool) {
	changed := false
	resolved := *n // copy

	// Resolve node ID via alias
	if canonical, ok := r.Resolve(n.NodeID); ok && canonical != n.NodeID {
		resolved.NodeID = canonical
		changed = true
	}

	// Apply type override
	if newType, ok := r.ResolveType(n.NodeID, n.EntityType); ok && newType != n.EntityType {
		resolved.EntityType = newType
		changed = true
	}

	return &resolved, changed
}

// ResolveEdge applies alias resolution to edge source/target IDs.
// Returns the potentially modified edge and whether any change was made.
func (r *EntityResolver) ResolveEdge(e *model.Edge) (*model.Edge, bool) {
	changed := false
	resolved := *e // copy

	if canonical, ok := r.Resolve(e.SourceID); ok && canonical != e.SourceID {
		resolved.SourceID = canonical
		changed = true
	}
	if canonical, ok := r.Resolve(e.TargetID); ok && canonical != e.TargetID {
		resolved.TargetID = canonical
		changed = true
	}

	// Recompute edge ID if source or target changed
	if changed {
		resolved.EdgeID = fmt.Sprintf("%s|%s|%s", resolved.SourceID, resolved.Relation, resolved.TargetID)
	}

	return &resolved, changed
}

// ResolveNodes applies alias resolution to a slice of nodes.
// Returns the resolved slice (same order, potentially modified IDs/types).
func (r *EntityResolver) ResolveNodes(nodes []model.Node) []model.Node {
	if r == nil || len(r.aliasMap) == 0 {
		return nodes
	}
	result := make([]model.Node, len(nodes))
	for i, n := range nodes {
		resolved, _ := r.ResolveNode(&n)
		result[i] = *resolved
	}
	return result
}

// AliasCount returns the number of registered aliases (for logging/diagnostics).
func (r *EntityResolver) AliasCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.aliasMap)
}

// TypeOverrideCount returns the number of registered type overrides (for logging/diagnostics).
func (r *EntityResolver) TypeOverrideCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.typeOverrides)
}

// ResolveEdges applies alias resolution to a slice of edges.
// Returns the resolved slice.
func (r *EntityResolver) ResolveEdges(edges []model.Edge) []model.Edge {
	if r == nil || len(r.aliasMap) == 0 {
		return edges
	}
	result := make([]model.Edge, len(edges))
	for i, e := range edges {
		resolved, _ := r.ResolveEdge(&e)
		result[i] = *resolved
	}
	return result
}


