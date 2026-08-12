package ingest

import (
	"strings"
	"sync"
)

// CoOccurrenceIndex tracks how often entity names appear together in the
// same chunk. This provides a data-driven signal for entity resolution:
// if two names frequently co-occur, they are more likely to refer to the
// same canonical entity (or closely related entities).
//
// Inspired by Hindsight's entity resolution (arxiv 2512.12818, eq. 2):
//   ρ(m) = argmax[α·sim_str(m,e) + β·sim_co(m,e) + γ·sim_temp(m,e)]
//
// We use co-occurrence as the sim_co signal: if a fuzzy candidate has
// high co-occurrence with the query entity's known associates, we lower
// the fuzzy matching threshold (more permissive).
type CoOccurrenceIndex struct {
	mu       sync.RWMutex
	// pairs maps "name1\x00name2" (sorted, lowercased) → count
	pairs map[string]int
	// entityAssociates maps name → set of names it co-occurs with
	entityAssociates map[string]map[string]bool
}

// NewCoOccurrenceIndex creates an empty co-occurrence index.
func NewCoOccurrenceIndex() *CoOccurrenceIndex {
	return &CoOccurrenceIndex{
		pairs:           make(map[string]int),
		entityAssociates: make(map[string]map[string]bool),
	}
}

// RecordChunk records co-occurrence relationships for entities extracted
// from the same chunk. All pairs are counted (undirected).
// Names are normalized to lowercase for consistent matching.
func (c *CoOccurrenceIndex) RecordChunk(entityNames []string) {
	if len(entityNames) < 2 {
		return
	}
	// Normalize: lowercase, trim, deduplicate within this chunk
	seen := make(map[string]bool)
	normalized := make([]string, 0, len(entityNames))
	for _, name := range entityNames {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		normalized = append(normalized, key)
	}
	if len(normalized) < 2 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Record all pairs
	for i := 0; i < len(normalized); i++ {
		for j := i + 1; j < len(normalized); j++ {
			pairKey := makePairKey(normalized[i], normalized[j])
			c.pairs[pairKey]++

			// Track associates
			if c.entityAssociates[normalized[i]] == nil {
				c.entityAssociates[normalized[i]] = make(map[string]bool)
			}
			c.entityAssociates[normalized[i]][normalized[j]] = true

			if c.entityAssociates[normalized[j]] == nil {
				c.entityAssociates[normalized[j]] = make(map[string]bool)
			}
			c.entityAssociates[normalized[j]][normalized[i]] = true
		}
	}
}

// CoOccurrenceCount returns how many times two names appeared together.
func (c *CoOccurrenceIndex) CoOccurrenceCount(name1, name2 string) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	pairKey := makePairKey(
		strings.ToLower(strings.TrimSpace(name1)),
		strings.ToLower(strings.TrimSpace(name2)),
	)
	return c.pairs[pairKey]
}

// AssociateOverlap returns the Jaccard overlap between the associate sets
// of two names. High overlap means the two names appear in similar contexts,
// suggesting they might refer to the same entity.
//
// This is the sim_co signal from Hindsight eq. 2.
func (c *CoOccurrenceIndex) AssociateOverlap(name1, name2 string) float64 {
	c.mu.RLock()
	defer c.mu.RUnlock()

	key1 := strings.ToLower(strings.TrimSpace(name1))
	key2 := strings.ToLower(strings.TrimSpace(name2))

	assoc1 := c.entityAssociates[key1]
	assoc2 := c.entityAssociates[key2]

	if len(assoc1) == 0 || len(assoc2) == 0 {
		return 0
	}

	// Jaccard similarity: |A ∩ B| / |A ∪ B|
	intersection := 0
	for a := range assoc1 {
		if assoc2[a] {
			intersection++
		}
	}
	union := len(assoc1) + len(assoc2) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}

// HasAssociates returns true if the name has any recorded co-occurrence associates.
func (c *CoOccurrenceIndex) HasAssociates(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	return len(c.entityAssociates[key]) > 0
}

// Stats returns summary statistics for logging.
func (c *CoOccurrenceIndex) Stats() (pairCount, entityCount int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.pairs), len(c.entityAssociates)
}

// makePairKey creates a canonical pair key (sorted, \x00-separated).
func makePairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "\x00" + b
}
