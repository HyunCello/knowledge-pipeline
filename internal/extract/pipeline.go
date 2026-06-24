package extract

import (
	"fmt"
	"log"
	"strings"
)

// PipelineExtractor implements a 2-tier NER pipeline:
//
//	Tier 1: GLiNER (HTTP :9999) — zero-shot, labels=person/org/tech/concept, threshold=0.4
//	Tier 2: Kiwi (HTTP :9998) — Korean morphological analyzer, NNP/NNG/SL
//
// MeCab tier removed (noise issue — "에", "플랫" etc).
// Merge strategy:
//   - GLiNER entities (tier 1) are always accepted (confidence ≥ threshold)
//   - Kiwi entities (tier 2) that don't overlap with tier 1 are added
//   - If a higher-tier entity has the same name, the lower-tier one is dropped
type PipelineExtractor struct {
	gliner *GlinerExtractor
	kiwi   *KiwiExtractor
}

// NewPipelineExtractor creates a 2-tier pipeline.
// Empty URLs use defaults: gliner=:9999, kiwi=:9998.
// Pass lazyStart=false for tests (disables auto server start).
func NewPipelineExtractor(glinerURL, kiwiURL string, lazyStart ...bool) *PipelineExtractor {
	ls := true
	if len(lazyStart) > 0 {
		ls = lazyStart[0]
	}
	pe := &PipelineExtractor{}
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

// Extract runs the 2-tier pipeline with cascading merge.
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

	// --- Merge: GLiNER priority, Kiwi fills gaps ---
	merged := mergeTiers(tier1, tier2)

	return &ExtractResult{
		Entities: merged,
		Method:   "pipeline",
		Count:    len(merged),
	}, nil
}

// mergeTiers merges entity tiers with GLiNER priority.
// Kiwi entities that overlap with GLiNER entities are dropped.
func mergeTiers(tier1, tier2 []Entity) []Entity {
	seen := make(map[string]bool)
	var merged []Entity

	// GLiNER first (higher confidence)
	for _, e := range tier1 {
		key := strings.ToLower(e.Name)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, e)
		}
	}

	// Kiwi — only add if not already seen
	for _, e := range tier2 {
		key := strings.ToLower(e.Name)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, e)
		}
	}

	return merged
}

// PostProcess cleans up NER entities: strip Korean particles, filter noise.
func PostProcess(entities []Entity) []Entity {
	var result []Entity
	for _, e := range entities {
		name := stripJosa(e.Name)
		if len([]rune(name)) < 2 {
			continue
		}
		e.Name = name
		result = append(result, e)
	}
	return result
}

// stripJosa removes Korean particles from entity names.
func stripJosa(text string) string {
	josaMulti := []string{
		"에서는", "에게는", "한테는", "으로는", "로는",
		"에서", "에게서", "한테서", "으로", "로써", "로서",
		"에게", "한테", "께서", "께",
		"이며", "이고", "이라", "이라서", "이어서",
	}
	josaSingle := []string{
		"은", "는", "이", "가", "을", "를", "의", "에", "로", "와", "과", "도", "만",
	}

	// Complex josa first (longest match)
	for _, j := range josaMulti {
		if strings.HasSuffix(text, j) && len([]rune(text)) > len([]rune(j))+1 {
			text = strings.TrimSuffix(text, j)
			return text
		}
	}

	// Single char josa
	for _, j := range josaSingle {
		if strings.HasSuffix(text, j) && len([]rune(text)) > 2 {
			text = strings.TrimSuffix(text, j)
			return text
		}
	}

	return text
}

// String returns a human-readable summary.
func (e *PipelineExtractor) String() string {
	return fmt.Sprintf("PipelineExtractor(gliner=%v, kiwi=%v)", e.gliner != nil, e.kiwi != nil)
}
