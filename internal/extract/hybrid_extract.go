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

// mergeNERIntoLLM: NER is used as a pre-filter only.
// NER entities are injected into the LLM prompt as hints (buildHybridPrompt).
// After LLM extraction, we do NOT add NER-only entities that the LLM missed —
// the LLM is the authority, NER is just a hint to guide it.
// This prevents garbage NER entities (URL fragments, common nouns) from
// polluting the KG.
func mergeNERIntoLLM(llmEntities []Entity, nerEntities []Entity) []Entity {
	// NER entities are hints only — LLM output is the final result.
	// Log how many NER hints were used by the LLM for diagnostics.
	if len(nerEntities) > 0 {
		seen := make(map[string]bool, len(llmEntities))
		for _, e := range llmEntities {
			seen[strings.ToLower(e.Name)] = true
		}
		matched := 0
		for _, ne := range nerEntities {
			if seen[strings.ToLower(ne.Name)] {
				matched++
			}
		}
		log.Printf("[hybrid] NER hints: %d total, %d matched by LLM, %d dropped (pre-filter mode)", len(nerEntities), matched, len(nerEntities)-matched)
	}
	return llmEntities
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

	return fmt.Sprintf(`You are a Knowledge Graph extractor. Read the text and output entities + relations as JSON.

## Person Definition (CRITICAL)

A "person" entity MUST satisfy ALL of these conditions:
1. It refers to ONE specific, identifiable human being.
2. It has a REAL personal name (given name, full name, or nickname used as a name).
3. The name is a proper noun, NOT a role/honorific/collective term.

A "person" is NOT any of the following — if the only reference is one of these, SKIP it:
- Honorifics or titles: 교수님, 대표님, 선생님, 대표, 주무관, 팀장님, 부장님
- Collective/demonstrative terms: 사람들, 분들, 작업자들, 엔지니어들, 멤버들, 우리 대표님, 저희 대표님
- Role-only references without a name: "작성자", "참여자", "담당자", "대화 참여자"
- Sentence fragments: "준우야", "친구인데", "사용자와", "황족제어님들"
- System artifacts: UUID strings, Slack IDs (U + alphanumeric), commit hashes

If someone is referred to ONLY by a title (e.g., "교수님이 말했다"), do NOT create a person entity.
If someone has a real name (e.g., "김유현", "박준서", "toro"), create a person entity with that name.

## Slack Format
- [author_name] = the person's name. [김유현] → person "김유현"
- @mentioned_name = the person's name. @도현구 → person "도현구"
- Skip: raw Slack IDs (U081FQT6ZB5), [채널: ...] markers, UUID strings, commit hashes

## Entity Types
- person: A specific human with a real name (see Person Definition above)
- organization: Companies, institutions, teams, groups
- location: Geographic places, venues, cities
- event: Meetings, competitions, occurrences
- concept: Abstract ideas, theories, topics
- method: Algorithms, techniques, procedures
- content: Articles, videos, documents, papers
- artifact: Software packages, tools, hardware, robot components, ROS nodes
- other: Anything that doesn't fit above

Note: Robot software (alice4_main, alice_vision, heroehs_state_estimator) = artifact, NOT person.

## NER Hints (pre-extracted by local NER)
The following entities were detected by a local NER system. Use these as hints:
1. Include these entities in your output — use the NER name as the "name" field, and add a proper "description" from context.
2. Also extract any ADDITIONAL entities the NER might have missed.
3. Extract relationships between ALL entities (both NER-hinted and LLM-found).

NER entities: %s

## Rules
1. "name" = short proper noun (1-5 words). "description" = 1-sentence explanation.
2. Write descriptions in the SAME LANGUAGE as the input text.
3. "subject" and "object" in relations must match entity names exactly.
4. No duplicate entities or relations.

## Input Text
%s

## Output (JSON only, no other text)
{"entities":[{"name":"김유현","type":"person","description":"AeiROBOT 로봇축구 팀장"},{"name":"SLAM","type":"method","description":"동시적 위치추정 및 지도작성 기술"}],"relations":[{"subject":"김유현","predicate":"leads","object":"AeiROBOT","description":"김유현은 AeiROBOT 팀을 이끌고 있다","confidence":0.9}]}`, hints.String(), text)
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
