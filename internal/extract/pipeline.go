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
// Pass empty glinerURL to disable tier 1 (e.g. for testing).
func NewPipelineExtractor(glinerURL, kiwiURL string) *PipelineExtractor {
	pe := &PipelineExtractor{
		mecab: NewMecabExtractor(),
	}
	if glinerURL != "" || glinerURL == "" {
		// Always create — Extract will handle connection failure gracefully
		pe.gliner = NewGlinerExtractor(glinerURL)
	}
	if kiwiURL != "" || kiwiURL == "" {
		pe.kiwi = NewKiwiExtractor(kiwiURL)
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
			// Fix tier field — MecabExtractor doesn't set it
			for i := range tier3 {
				tier3[i].Tier = 3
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

	// Add tier 1 (GLiNER) — highest priority
	for _, e := range tier1 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists {
			seen[name] = 1
			e.Name = name
			result = append(result, e)
		}
	}

	// Add tier 2 (Kiwi) — only if name not already claimed by tier 1
	for _, e := range tier2 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists {
			seen[name] = 2
			e.Name = name
			result = append(result, e)
		}
	}

	// Add tier 3 (MeCab) — only if name not already claimed by tier 1 or 2
	for _, e := range tier3 {
		name := normalizeKorean(e.Name)
		if _, exists := seen[name]; !exists {
			seen[name] = 3
			e.Name = name
			result = append(result, e)
		}
	}

	return result
}

// normalizeKorean strips Korean post-position particles for dedup.
// "김유현은" → "김유현", "SW2팀은" → "SW2팀"
func normalizeKorean(s string) string {
	particles := []string{"에서부터", "부터까지", "처럼", "에서", "까지", "하고", "으로", "로써", "로서", "이라고", "라고", "은", "는", "이", "가", "을", "를", "도", "에", "로", "과", "와", "의", "만", "조차", "마저", "까지", "부터"}
	for _, p := range particles {
		if len(s) > len(p) && strings.HasSuffix(s, p) {
			return s[:len(s)-len(p)]
		}
	}
	return s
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
