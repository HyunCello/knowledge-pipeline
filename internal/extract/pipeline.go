package extract

import (
	"fmt"
	"log"
	"strings"
)

// PipelineExtractor implements a 3-tier NER pipeline:
//
//	Tier 1: GLiNER (HTTP :9999) — zero-shot, labels=person/org/tech/concept, threshold=0.5
//	Tier 2: Kiwi (HTTP :9998) — Korean morphological analyzer, NNP/NNG/SL
//	Tier 3: MeCab (subprocess) — final fallback, NNP/NNG/SL with heuristic
//
// Merge strategy:
//   - GLiNER entities (tier 1) are always accepted (confidence ≥ 0.5 by threshold)
//   - Kiwi entities (tier 2) that don't overlap with tier 1 are added
//   - MeCab entities (tier 3) that don't overlap with tier 1 or 2 are added
//   - If a higher-tier entity has the same name, the lower-tier one is dropped
//   - Auto dictionary learning: GLiNER-hits are fed back as training signal
type PipelineExtractor struct {
	gliner *GlinerExtractor
	kiwi   *KiwiExtractor
	mecab  *MecabExtractor
}

// NewPipelineExtractor creates a 3-tier pipeline.
// Empty URLs use defaults: gliner=:9999, kiwi=:9998.
// Pass lazyStart=false for tests (disables auto server start).
func NewPipelineExtractor(glinerURL, kiwiURL string, lazyStart ...bool) *PipelineExtractor {
	ls := true
	if len(lazyStart) > 0 {
		ls = lazyStart[0]
	}
	pe := &PipelineExtractor{
		mecab: NewMecabExtractor(""),
	}
	if ls {
		pe.gliner = NewGlinerExtractor(glinerURL)
		pe.kiwi = NewKiwiExtractor(kiwiURL)
	} else {
		pe.gliner = NewGlinerExtractor(glinerURL, WithLazyStart(false))
		pe.kiwi = NewKiwiExtractor(kiwiURL, false)
	}
	return pe
}

func (e *PipelineExtractor) Name() string { return "pipeline" }

// Extract runs the 3-tier pipeline with cascading merge.
func (e *PipelineExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "pipeline"}, nil
	}

	// --- Tier 1: GLiNER ---
	var tier1 []Entity
	if e.gliner != nil {
		r, err := e.gliner.Extract(text)
		if err != nil {
			log.Printf("[pipeline] tier1 gliner failed: %v — skipping", err)
		} else if r != nil {
			tier1 = r.Entities
		}
	}

	// --- Tier 2: Kiwi ---
	var tier2 []Entity
	if e.kiwi != nil {
		r, err := e.kiwi.Extract(text)
		if err != nil {
			log.Printf("[pipeline] tier2 kiwi failed: %v — skipping", err)
		} else if r != nil {
			tier2 = r.Entities
		}
	}

	// --- Tier 3: MeCab ---
	var tier3 []Entity
	if e.mecab != nil {
		r, err := e.mecab.Extract(text)
		if err != nil {
			log.Printf("[pipeline] tier3 mecab failed: %v — skipping", err)
		} else if r != nil {
			tier3 = r.Entities
			// Fix tier + confidence fields — MecabExtractor may return tier=3 or tier=4 (heuristic)
			for i := range tier3 {
				if tier3[i].Source == "heuristic" {
					tier3[i].Tier = 4
				} else {
					tier3[i].Tier = 3
				}
				if tier3[i].Confidence == 0 {
					tier3[i].Confidence = mecabConfidence(tier3[i].Type)
				}
			}
		}
	}

	// --- Merge: higher tier wins, name dedup ---
	merged := mergeTiers(tier1, tier2, tier3)

	// --- Auto dictionary learning ---
	e.learnFromGliner(tier1)

	return &ExtractResult{
		Entities: merged,
		Method:   "pipeline",
		Count:    len(merged),
	}, nil
}

// mergeTiers merges entities from 3 tiers.
// Same-name entities from higher tiers override lower tiers.
// Lower-tier entities with different names are appended.
// Korean particle suffixes (은/는/이/가/을/를/도/에/로/과/와/에서/부터/까지/처럼/의) are stripped before dedup.
func mergeTiers(tier1, tier2, tier3 []Entity) []Entity {
	seen := make(map[string]int) // normalized name → tier that claimed it
	var result []Entity

	// Collect all claimed names for substring check
	claimedNames := make([]string, 0)

	// isSubsumed checks if a shorter name is a substring of an already-claimed longer name.
	// e.g. "에이" is subsumed by "에이로봇", "플랫" is subsumed by "플랫폼"
	isSubsumed := func(name string) bool {
		for _, c := range claimedNames {
			if len(c) > len(name) && strings.Contains(c, name) {
				return true
			}
		}
		return false
	}

	// Add tier 1 (GLiNER) — highest priority
	for _, e := range tier1 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists {
			seen[name] = 1
			e.Name = name
			result = append(result, e)
			claimedNames = append(claimedNames, name)
		}
	}

	// Add tier 2 (Kiwi) — only if name not already claimed by tier 1
	for _, e := range tier2 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists {
			seen[name] = 2
			e.Name = name
			result = append(result, e)
			claimedNames = append(claimedNames, name)
		}
	}

	// Add tier 3 (MeCab) — only if name not already claimed by tier 1 or 2
	// AND not a substring of an already-claimed longer name
	for _, e := range tier3 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists && !isSubsumed(name) {
			seen[name] = 3
			e.Name = name
			result = append(result, e)
		}
	}

	return result
}

// normalizeAliases maps known entity name variants to a canonical form.
// This handles company/product names with mixed script variants:
//
//	"AROBOT" ↔ "AeiROBOT" ↔ "AeiROBOT&HERoEHS" → "AeiROBOT"
//	"HERoEHS" ↔ "HERoEHS" → "HERoEHS"
//
// The canonical form is the most representative spelling (usually the official one).
// Case-insensitive matching: "arobot" → "AeiROBOT".
func normalizeAliases(s string) string {
	// Canonical alias map: variant → canonical
	// Keys are lowercased for case-insensitive lookup.
	aliases := map[string]string{
		"arobot":       "AeiROBOT",
		"aeirobot":     "AeiROBOT",
		"aei robot":    "AeiROBOT",
		"heroehs":      "HERoEHS",
		"her oehs":     "HERoEHS",
		"arobot&heroehs": "AeiROBOT&HERoEHS",
	}
	if canonical, ok := aliases[strings.ToLower(s)]; ok {
		return canonical
	}
	return s
}

// normalizeKorean strips Korean post-position particles for dedup,
// then applies alias normalization.
// "김유현은" → "김유현", "도현구로부터" → "도현구"
// "AROBOT" → "AeiROBOT", "arobot" → "AeiROBOT"
// Iteratively strips particles from the end until no more match,
// handling compound particles like "으로부터" = "으로" + "부터".
func normalizeKorean(s string) string {
	particles := []string{
		// 4-char particles first (longest match)
		"에서부터", "부터까지", "이라고",
		// 3-char particles
		"처럼", "로써", "로서", "이라고", "라고",
		// 2-char particles
		"에서", "까지", "하고", "으로",
		// 1-char particles
		"은", "는", "이", "가", "을", "를", "도", "에", "로", "과", "와", "의", "만", "조차", "마저", "부터",
	}
	changed := true
	for changed {
		changed = false
		for _, p := range particles {
			if len(s) > len(p) && strings.HasSuffix(s, p) {
				s = s[:len(s)-len(p)]
				changed = true
				break // restart from longest after each strip
			}
		}
	}
	return normalizeAliases(s)
}

// mecabConfidence assigns confidence to MeCab entities based on type.
func mecabConfidence(entityType string) float64 {
	switch entityType {
	case "proper_noun":
		return 0.4
	case "common_noun":
		return 0.25
	case "person":
		return 0.4
	case "location":
		return 0.35
	case "organization":
		return 0.35
	case "noun":
		return 0.2
	default:
		return 0.2
	}
}

// learnFromGliner feeds GLiNER-hits back as auto-dictionary signal.
// This is the foundation for automatic dictionary learning —
// GLiNER's zero-shot decisions become training data for MeCab/Kiwi.
// Currently logs; future: write to persistent dictionary file.
func (e *PipelineExtractor) learnFromGliner(glinerEntities []Entity) {
	if len(glinerEntities) == 0 {
		return
	}
	// TODO: Write to auto-dictionary file (e.g. workspace/auto_dict.jsonl)
	// Each line: {"name": "...", "type": "person", "confidence": 0.92, "source": "gliner", "ts": "..."}
	// MeCab user dictionary can be regenerated from this file periodically.
	log.Printf("[pipeline] auto-dict: %d GLiNER entities available for learning", len(glinerEntities))
}

// PipelineStats returns debug info about the pipeline configuration.
func (e *PipelineExtractor) PipelineStats() string {
	gliner := "disabled"
	if e.gliner != nil {
		gliner = e.gliner.baseURL
	}
	kiwi := "disabled"
	if e.kiwi != nil {
		kiwi = e.kiwi.baseURL
	}
	return fmt.Sprintf("pipeline{tier1=gliner(%s), tier2=kiwi(%s), tier3=mecab}", gliner, kiwi)
}
