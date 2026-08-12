package consolidate

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// Config holds the consolidation configuration.
// consolidation is the lightweight near-dup merge + contradiction detection
// that runs after each entity upsert (sync_turn).
//
// Inspired by Hindsight's reflect/consolidation (arxiv 2512.12818, §4.1.5, §5.5):
// - Near-dup merge: cos ≥ 0.97 → merge (Hindsight's near-duplicate reconciliation)
// - Contradiction: LLM 1 call to classify reinforce/weaken/contradict → confidence adjust
//   (Hindsight eq. 26: c' = c±α, contradict = c-2α)
type Config struct {
	// EmbedAPIBase is the OpenAI-compatible embeddings API URL.
	EmbedAPIBase string
	// EmbedModel is the embedding model name (e.g., "KURE-v1").
	EmbedModel string
	// EmbedAPIKey is the API key for embeddings.
	EmbedAPIKey string

	// LLMAPIBase is the OpenAI-compatible LLM API URL.
	LLMAPIBase string
	// LLMModel is the LLM model name for contradiction detection.
	LLMModel string
	// LLMAPIKey is the API key for LLM.
	LLMAPIKey string

	// NearDupThreshold is the cosine similarity threshold for near-dup merge.
	// Default: 0.97 (matches Hindsight).
	NearDupThreshold float64

	// ConfidenceStep is the step size α for opinion reinforcement (eq. 26).
	// Default: 0.1
	ConfidenceStep float64

	// Enabled controls whether consolidation runs at all.
	Enabled bool
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		NearDupThreshold: 0.97,
		ConfidenceStep:   0.1,
		Enabled:          true,
	}
}

// Consolidator runs lightweight consolidation after each entity upsert.
type Consolidator struct {
	cfg    *Config
	embed  *EmbeddingClient
	assess *LLMAssessor
}

// NewConsolidator creates a new Consolidator from config.
func NewConsolidator(cfg *Config) *Consolidator {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	var embed *EmbeddingClient
	if cfg.EmbedAPIBase != "" {
		embed = NewEmbeddingClient(cfg.EmbedAPIBase, cfg.EmbedModel, cfg.EmbedAPIKey)
	}
	var assess *LLMAssessor
	if cfg.LLMAPIBase != "" {
		assess = NewLLMAssessor(cfg.LLMAPIBase, cfg.LLMModel, cfg.LLMAPIKey)
	}
	return &Consolidator{cfg: cfg, embed: embed, assess: assess}
}

// ConsolidateEntity runs lightweight consolidation after a new entity is upserted.
// Steps:
//  1. Find existing nodes with the same canonical name
//  2. If found, compare descriptions via embedding cosine similarity
//     - cos ≥ NearDupThreshold → merge (near-dup: same fact, different wording)
//  3. If descriptions are different, call LLM once to classify the relationship
//     - reinforce: keep both, record as supporting evidence
//     - weaken: lower confidence slightly
//     - contradict: lower confidence more, record conflict resolution
//     - neutral: no action needed
//
// Only runs when the entity has a non-empty description (can't consolidate empty).
func (c *Consolidator) ConsolidateEntity(ss store.SearchStore, existing *model.Node, inserted bool) {
	if !c.cfg.Enabled || ss == nil || existing == nil || existing.Description == "" {
		return
	}
	if !inserted {
		// Only consolidate on first insert, not on update (avoid infinite loops)
		return
	}

	// Step 1: Find existing nodes with the same canonical name
	existingNodes, err := ss.FindNodesByName(existing.Name, 5)
	if err != nil {
		log.Printf("[consolidate] FindNodesByName(%q) error: %v", existing.Name, err)
		return
	}

	// Filter out self
	var candidates []store.NodeMatch
	for _, n := range existingNodes {
		if n.ID != existing.NodeID && n.Description != "" {
			candidates = append(candidates, n)
		}
	}
	if len(candidates) == 0 {
		return // No existing nodes to consolidate with
	}

	log.Printf("[consolidate] %q: found %d existing nodes, checking for near-dup/contradiction",
		existing.Name, len(candidates))

	// Step 2: Get embedding for the new entity's description
	var newDesc string
	// Use the most descriptive text available
	if existing.Description != "" {
		newDesc = existing.Description
	} else {
		newDesc = existing.Name
	}

	// Step 3: Check each candidate
	for _, candidate := range candidates {
		c.checkCandidate(ss, existing, candidate, newDesc)
	}
}

// checkCandidate checks a single existing node against the new entity.
func (c *Consolidator) checkCandidate(ss store.SearchStore, existing *model.Node, candidate store.NodeMatch, newDesc string) {
	// Step 3a: Compute embedding cosine similarity
	if c.embed != nil && candidate.Description != "" {
		embedding, err := c.embed.Embed(newDesc)
		if err != nil {
			log.Printf("[consolidate] embed error for %q: %v", existing.Name, err)
			return
		}
		existingEmbedding, err := c.embed.Embed(candidate.Description)
		if err != nil {
			log.Printf("[consolidate] embed error for candidate %q: %v", candidate.ID, err)
			return
		}
		cosSim := CosineSimilarity(embedding, existingEmbedding)

		// Near-dup: cos ≥ threshold → merge
		if cosSim >= c.cfg.NearDupThreshold {
			log.Printf("[consolidate] near-dup: %q (cos=%.4f) — merging with %q",
				existing.Name, cosSim, candidate.ID)
			// Merge: keep the longer/more detailed description
			mergedDesc := candidate.Description
			if len(newDesc) > len(candidate.Description) {
				mergedDesc = newDesc
			}
			if err := ss.UpdateNodeDescription(candidate.ID, mergedDesc); err != nil {
				log.Printf("[consolidate] merge error: %v", err)
			}
			return
		}

		// If similarity is high but below threshold, and descriptions are different
		// enough, we may need contradiction detection
		if cosSim < 0.5 {
			// Very different embeddings — likely unrelated content
			log.Printf("[consolidate] %q: cos=%.4f with %q — unrelated, skipping",
				existing.Name, cosSim, candidate.ID)
			return
		}
	}

	// Step 3b: LLM contradiction detection
	// Only call LLM if the descriptions are significantly different
	if c.assess == nil || candidate.Description == "" {
		return
	}

	// Check if descriptions are actually different (not just worded differently)
	// Simple check: normalized string length difference > 30% or different content
	if areDescriptionsEquivalent(newDesc, candidate.Description) {
		return // Same content, no need for LLM
	}

	assessment, err := c.assess.Assess(existing.Name, candidate.Description, newDesc)
	if err != nil {
		log.Printf("[consolidate] assess error for %q: %v", existing.Name, err)
		return
	}

	log.Printf("[consolidate] %q: assessment=%s (existing=%q vs new=%q)",
		existing.Name, assessment, truncate(candidate.Description, 40), truncate(newDesc, 40))

	step := c.cfg.ConfidenceStep

	switch assessment {
	case AssessReinforce:
		// New info supports existing — keep the more detailed description
		mergedDesc := newDesc
		if len(candidate.Description) > len(newDesc) {
			mergedDesc = candidate.Description + "\n" + newDesc
		} else {
			mergedDesc = newDesc + "\n" + candidate.Description
		}
		// Update the existing node (which has higher degree/connections)
		if err := ss.UpdateNodeDescription(candidate.ID, mergedDesc); err != nil {
			log.Printf("[consolidate] reinforce merge error: %v", err)
		}
		// Boost confidence
		newConf := candidate.Confidence + step
		if newConf > 1.0 {
			newConf = 1.0
		}
		_ = ss.SetNodeConflictResolution(candidate.ID, "reinforced_by_"+existing.Name, newConf)

	case AssessWeaken:
		// New info partially undermines — slightly lower confidence, record note
		newConf := candidate.Confidence - step
		if newConf < 0.1 {
			newConf = 0.1
		}
		_ = ss.SetNodeConflictResolution(candidate.ID,
			fmt.Sprintf("weakened_by_%s_%s", existing.Name, truncate(newDesc, 30)), newConf)

	case AssessContradict:
		// New info contradicts — lower confidence by 2*step, record conflict (eq. 26)
		newConf := candidate.Confidence - 2*step
		if newConf < 0.1 {
			newConf = 0.1
		}
		_ = ss.SetNodeConflictResolution(candidate.ID,
			fmt.Sprintf("contradiction_%s_vs_%s", truncate(candidate.Description, 30), truncate(newDesc, 30)),
			newConf)

	case AssessDuplicate:
		// Should be caught by embedding above, but handle as fallback
		mergedDesc := candidate.Description
		if len(newDesc) > len(candidate.Description) {
			mergedDesc = newDesc
		}
		_ = ss.UpdateNodeDescription(candidate.ID, mergedDesc)

	default: // neutral
		// No action
	}
}

// areDescriptionsEquivalent checks if two descriptions are roughly the same content.
func areDescriptionsEquivalent(a, b string) bool {
	// Normalize: lowercase, trim, remove whitespace
	a = normalizeDesc(a)
	b = normalizeDesc(b)
	if a == b {
		return true
	}
	// If one contains the other, they're equivalent
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	return false
}

func normalizeDesc(s string) string {
	// Lowercase
	s = strings.ToLower(s)
	// Trim
	s = strings.TrimSpace(s)
	// Collapse whitespace
	parts := strings.Fields(s)
	return strings.Join(parts, " ")
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "..."
}

// TimeNow is a variable for testing (can be overridden).
var TimeNow = time.Now