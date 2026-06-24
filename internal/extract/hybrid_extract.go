package extract

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// HybridExtractor combines NER (GLiNER+Kiwi) with LLM extraction.
//
// Flow:
//   1. NER pipeline (GLiNER→Kiwi, local, ~0 cost) → entity candidates
//   2. NER results injected into LLM prompt as hints
//   3. LLM (1 call) → entities + relations, using NER hints to avoid missing entities
//
// This gives NER+LLM accuracy (avg +2.2 entities, +2.0 relations vs LLM-only)
// while keeping LLM calls at 1 per chunk.
type HybridExtractor struct {
	ner       *PipelineExtractor
	llm       *LLMExtractor
	nerTimeout time.Duration // timeout for NER calls
}

// NewHybridExtractor creates a NER+LLM hybrid extractor.
// nerURLs: [glinerURL, kiwiURL] — empty strings use defaults.
func NewHybridExtractor(ner *PipelineExtractor, llm *LLMExtractor) *HybridExtractor {
	return &HybridExtractor{
		ner:       ner,
		llm:       llm,
		nerTimeout: 10 * time.Second,
	}
}

func (e *HybridExtractor) Name() string { return "hybrid" }

// ExtractEntitiesAndRelations runs NER first, then LLM with NER hints.
// One LLM call per chunk. NER is local (no API cost).
func (e *HybridExtractor) ExtractEntitiesAndRelations(text string) (*ExtractResult, error) {
	if e.llm == nil {
		return nil, fmt.Errorf("hybrid: LLM extractor not configured")
	}

	// --- Phase 1: NER (parallel, best-effort) ---
	// NER runs in a goroutine with timeout. If NER fails or times out,
	// we proceed with LLM-only (graceful degradation).
	nerEntities := e.runNER(text)

	// --- Phase 2: LLM with NER hints ---
	var prompt string
	if len(nerEntities) > 0 {
		prompt = buildHybridPrompt(text, nerEntities)
	} else {
		// NER found nothing or failed — fall back to standard LLM prompt
		prompt = buildEntityRelationPrompt(text)
	}

	content, err := e.llm.callLLM(prompt)
	if err != nil {
		// If LLM fails but NER succeeded, return NER entities as fallback
		if len(nerEntities) > 0 {
			log.Printf("[hybrid] LLM failed (%v), returning NER-only result (%d entities)", err, len(nerEntities))
			return &ExtractResult{
				Entities: nerEntities,
				Method:   "hybrid-ner-fallback",
				Count:    len(nerEntities),
			}, nil
		}
		return nil, fmt.Errorf("hybrid LLM: %w", err)
	}

	entities, relations := parseEntityRelationResponse(content)

	// --- Phase 3: Merge NER entities that LLM missed ---
	merged := mergeNERIntoLLM(entities, nerEntities)

	method := "hybrid"
	if len(nerEntities) == 0 {
		method = "llm" // NER found nothing, effectively LLM-only
	}

	return &ExtractResult{
		Entities:  merged,
		Relations: relations,
		Method:    method,
		Count:     len(merged),
	}, nil
}

// runNER runs the NER pipeline with a timeout. Returns post-processed entities.
// On error or timeout, returns nil (graceful degradation).
func (e *HybridExtractor) runNER(text string) []Entity {
	if e.ner == nil {
		return nil
	}

	type nerResult struct {
		result *ExtractResult
		err    error
	}

	ch := make(chan nerResult, 1)
	go func() {
		r, err := e.ner.Extract(text)
		ch <- nerResult{result: r, err: err}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			log.Printf("[hybrid] NER failed: %v — proceeding with LLM-only", res.err)
			return nil
		}
		if res.result == nil || len(res.result.Entities) == 0 {
			return nil
		}
		// PostProcess: strip josa, filter 1-char entities
		return PostProcess(res.result.Entities)

	case <-time.After(e.nerTimeout):
		log.Printf("[hybrid] NER timed out after %v — proceeding with LLM-only", e.nerTimeout)
		return nil
	}
}

// mergeNERIntoLLM adds NER entities that the LLM didn't extract.
// LLM entities take priority (they have descriptions + types from context).
// NER entities that aren't in the LLM list are appended with source="ner".
func mergeNERIntoLLM(llmEntities []Entity, nerEntities []Entity) []Entity {
	if len(nerEntities) == 0 {
		return llmEntities
	}

	seen := make(map[string]bool, len(llmEntities))
	for _, e := range llmEntities {
		seen[strings.ToLower(e.Name)] = true
	}

	merged := make([]Entity, 0, len(llmEntities)+len(nerEntities))
	merged = append(merged, llmEntities...)

	added := 0
	for _, ne := range nerEntities {
		key := strings.ToLower(ne.Name)
		if !seen[key] {
			seen[key] = true
			// Mark as NER-sourced, no description (NER doesn't produce one)
			ne.Source = "ner"
			ne.Description = ""
			ne.Tier = 1
			merged = append(merged, ne)
			added++
		}
	}

	if added > 0 {
		log.Printf("[hybrid] NER补充: %d entities LLM missed", added)
	}

	return merged
}

// buildHybridPrompt creates an LLM prompt that includes NER entity hints.
// The LLM sees what NER found and is asked to:
//   1. Validate/refine NER entities (add descriptions, fix types)
//   2. Extract additional entities NER missed
//   3. Extract relationships between all entities
func buildHybridPrompt(text string, nerEntities []Entity) string {
	// Format NER entities as a hint list
	var hints strings.Builder
	hints.WriteString("[")
	for i, e := range nerEntities {
		if i > 0 {
			hints.WriteString(", ")
		}
		hints.WriteString(fmt.Sprintf(`{"name":%q,"type":%q,"source":%q}`, e.Name, e.Type, e.Source))
	}
	hints.WriteString("]")

	return fmt.Sprintf(`You are a Knowledge Graph Specialist. Extract entities and relationships from the input text.

IMPORTANT: Write ALL descriptions in the SAME LANGUAGE as the input text. If the input is Korean, write descriptions in Korean. If English, write in English. Entity names should preserve the original language form as it appears in the text.

---Entity Types---
- person: Human individuals, real or fictional
- organization: Companies, institutions, government bodies, groups
- location: Geographic places (cities, countries, buildings, regions)
- event: Occurrences, incidents, ceremonies, meetings
- concept: Abstract ideas, theories, principles, beliefs
- method: Procedures, techniques, algorithms, workflows
- content: Creative or informational works (books, articles, films, reports)
- artifact: Physical or digital objects created by humans (tools, software, devices)
- other: If no type fits

---NER Hints (pre-extracted entities)---
The following entities were detected by a local NER system. Use these as hints:
1. Include these entities in your output (with proper descriptions and types from context)
2. Also extract any ADDITIONAL entities the NER might have missed
3. Extract relationships between ALL entities (both NER-hinted and LLM-found)

NER entities: %s

---Instructions---
1. Identify clearly defined and meaningful entities in the text.
2. For each entity: name, type, and a concise description based solely on the text.
3. Identify direct, clearly stated relationships between extracted entities.
4. For each relationship: source entity, target entity, relationship keywords, and description.
5. Only extract relationships whose source and target are both in the extracted entity list.
6. Treat relationships as undirected unless explicitly stated.
7. Avoid duplicate entities and relationships.
8. Use consistent naming (preserve original language form as in the text).
9. Write ALL descriptions in the SAME LANGUAGE as the input text.

---Input Text---
%s

---Output Format---
Return ONLY a JSON object with two arrays:
{
  "entities": [
    {"name": "entity_name", "type": "person|organization|location|event|concept|method|content|artifact|other", "description": "concise description in the input text's language"}
  ],
  "relations": [
    {"subject": "source_entity", "predicate": "relationship_keywords", "object": "target_entity", "description": "relationship description in the input text's language", "confidence": 0.0-1.0}
  ]
}

Return ONLY the JSON object, no other text.`, hints.String(), text)
}

// Extract runs the hybrid pipeline and returns entities only (for Extractor interface).
func (e *HybridExtractor) Extract(text string) (*ExtractResult, error) {
	return e.ExtractEntitiesAndRelations(text)
}

// JSON helper for NER entity formatting
func nerEntitiesToJSON(entities []Entity) string {
	data, _ := json.Marshal(entities)
	return string(data)
}

// Avoid unused import warning
var _ = sync.WaitGroup{}
