package ingest

import (
	"math"
	"strings"

	"github.com/xrash/smetrics"
)

// FuzzyMatcher provides entropy-gated fuzzy string matching for Korean names.
// It uses JaroWinkler similarity on jamo-decomposed strings to catch typos
// and minor variations (민쥰 ≈ 민준).
//
// The entropy gate prevents false matches on very short or low-entropy names
// (e.g., "이" or "김") where fuzzy matching is unreliable.
type FuzzyMatcher struct {
	// MinSimilarity is the JaroWinkler threshold for a match (default 0.9).
	MinSimilarity float64
	// MinLength is the minimum name length for fuzzy matching (default 2).
	// Names shorter than this are too ambiguous for fuzzy matching.
	MinLength int
	// MinEntropy is the minimum Shannon entropy for fuzzy matching (default 1.0).
	// Korean syllables have higher entropy than Latin, so we use a lower threshold
	// than Graphiti's 1.5 (which was tuned for English).
	MinEntropy float64
}

// NewFuzzyMatcher creates a FuzzyMatcher with Korean-tuned defaults.
func NewFuzzyMatcher() *FuzzyMatcher {
	return &FuzzyMatcher{
		MinSimilarity: 0.9,
		MinLength:     2,
		MinEntropy:    1.0,
	}
}

// Match returns the JaroWinkler similarity between two names after jamo decomposition.
// Returns 0.0 if either name fails the entropy gate.
func (f *FuzzyMatcher) Match(a, b string) float64 {
	if f == nil {
		return 0
	}
	if len(a) < f.MinLength || len(b) < f.MinLength {
		return 0
	}
	if !passesEntropyGate(a, f.MinEntropy) || !passesEntropyGate(b, f.MinEntropy) {
		return 0
	}
	// Decompose to jamo for character-level comparison
	ja := DecomposeJamo(a)
	jb := DecomposeJamo(b)
	return smetrics.JaroWinkler(ja, jb, 0.7, 4)
}

// IsMatch returns true if the JaroWinkler similarity meets the threshold.
func (f *FuzzyMatcher) IsMatch(a, b string) bool {
	return f.Match(a, b) >= f.MinSimilarity
}

// passesEntropyGate checks if a string has enough character diversity for fuzzy matching.
// Shannon entropy H = -Σ p(x) * log2(p(x))
// "이" → entropy ~0 (single char) → blocked
// "유현" → entropy ~1.0 → passes
// "김유현" → entropy ~1.5 → passes
func passesEntropyGate(s string, minEntropy float64) bool {
	if len(s) == 0 {
		return false
	}
	// Count character frequencies
	freq := make(map[rune]int)
	for _, r := range s {
		freq[r]++
	}
	total := 0
	for _, c := range freq {
		total += c
	}
	if total == 0 {
		return false
	}
	// Shannon entropy
	entropy := 0.0
	for _, c := range freq {
		p := float64(c) / float64(total)
		entropy -= p * math.Log2(p)
	}
	return entropy >= minEntropy
}

// BestMatch finds the best matching candidate from a list.
// Returns the best match string and its similarity score.
// If no candidate passes the threshold, returns ("", 0).
func (f *FuzzyMatcher) BestMatch(query string, candidates []string) (string, float64) {
	if f == nil || query == "" || len(candidates) == 0 {
		return "", 0
	}
	bestScore := 0.0
	bestMatch := ""
	for _, c := range candidates {
		score := f.Match(query, c)
		if score > bestScore {
			bestScore = score
			bestMatch = c
		}
	}
	if bestScore >= f.MinSimilarity {
		return bestMatch, bestScore
	}
	return "", 0
}

// NormalizeForMatch normalizes a name for fuzzy matching by:
// 1. Stripping honorifics
// 2. Stripping surnames
// 3. Lowercasing
// This is used to build a normalized index for Tier 3 matching.
func NormalizeForMatch(name string, normalizer *KoreanNameNormalizer) string {
	if normalizer == nil {
		return strings.ToLower(strings.TrimSpace(name))
	}
	normalized, _ := normalizer.Normalize(name)
	return strings.ToLower(strings.TrimSpace(normalized))
}
