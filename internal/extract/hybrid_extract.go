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
//   1. NER pipeline (GLiNER→Kiwi, local, ~0 cost) → entity candidates (hints)
//   2. LLM (1st call) → entities + relations, using NER hints
//   3. Kiwi POS validation: entity names that are all NNG (common nouns) → "suspicious"
//   4. LLM (2nd call, ASYNC) → judge: keep or drop — runs in background,
//      drops are applied to KG after the chunk is already upserted.
//
// The 2nd LLM call is non-blocking: suspicious entities are sent to a
// background goroutine pool. The chunk proceeds to KG upsert immediately.
// When the 2nd LLM returns, dropped entities are removed from the KG.
type HybridExtractor struct {
	ner        *PipelineExtractor
	llm        *LLMExtractor
	kiwi       *KiwiExtractor // for POS-based post-validation
	nerTimeout time.Duration  // timeout for NER calls
	// asyncJudgePool handles 2nd LLM judgments in the background.
	// Buffered channel + worker goroutines prevent unbounded goroutine growth.
	judgeCh       chan judgeTask
	judgeWg       sync.WaitGroup
	judgeOnce     sync.Once
	dropCallback  func(entityNames []string) // called from judge workers to remove entities from KG
	// disable2ndLLM disables the 2nd LLM judgment entirely (Kiwi POS + async judge).
	// Set via config: ner.disable_2nd_llm: true
	disable2ndLLM bool
}

// judgeTask represents a suspicious entity batch for async 2nd LLM judgment.
type judgeTask struct {
	entities     []Entity
	suspicious   map[string]bool
	originalText string
	// Callback to remove dropped entities from KG after judgment.
	// Set by the pipeline before extraction starts.
	dropCallback func(entityNames []string)
}

// NewHybridExtractor creates a NER+LLM hybrid extractor.
// nerURLs: [glinerURL, kiwiURL] — empty strings use defaults.
func NewHybridExtractor(ner *PipelineExtractor, llm *LLMExtractor, kiwi *KiwiExtractor) *HybridExtractor {
	h := &HybridExtractor{
		ner:        ner,
		llm:        llm,
		kiwi:       kiwi,
		nerTimeout: 10 * time.Second,
	}
	h.startJudgeWorkers(1)
	return h
}

// startJudgeWorkers launches background goroutines for async 2nd LLM judgment.
func (h *HybridExtractor) startJudgeWorkers(n int) {
	h.judgeCh = make(chan judgeTask, 100)
	for i := 0; i < n; i++ {
		h.judgeWg.Add(1)
		go func() {
			defer h.judgeWg.Done()
			for task := range h.judgeCh {
				dropSet := h.llmJudgeSuspicious(task.entities, task.suspicious, task.originalText)
				if len(dropSet) > 0 && task.dropCallback != nil {
					names := make([]string, 0, len(dropSet))
					for name := range dropSet {
						names = append(names, name)
					}
					task.dropCallback(names)
				}
			}
		}()
	}
}

// SetDropCallback sets the callback used to remove entities from the KG
// after async 2nd LLM judgment. Must be called before extraction starts.
func (h *HybridExtractor) SetDropCallback(cb func(entityNames []string)) {
	h.dropCallback = cb
}

// SetDisable2ndLLM disables the 2nd LLM judgment (Kiwi POS + async judge).
// When true, only the 1st LLM call + prompt self-filtering is used.
func (h *HybridExtractor) SetDisable2ndLLM(disable bool) {
	h.disable2ndLLM = disable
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

	// --- Phase 1.5: Skip LLM for short chunks with no NER entities ---
	// Short messages like "ㅋㅋㅋ", "네", "확인했습니다" have no entities.
	// NER found nothing → LLM won't find anything either. Skip the LLM call.
	if len(nerEntities) == 0 && len([]rune(text)) < 100 {
		return &ExtractResult{
			Entities: nil,
			Relations: nil,
			Method:   "hybrid-skip-short",
			Count:    0,
		}, nil
	}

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

	// --- Phase 3: Kiwi POS validation (LLM → NER → LLM) ---
	// Use Kiwi to POS-tag entity names. If all tokens are NNG (common noun),
	// the entity is "suspicious" — send only those to a 2nd LLM call for judgment.
	entities = e.kiwiValidate(entities, text)

	// --- Phase 4: Merge NER entities that LLM missed ---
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
5. **Do NOT extract common nouns, generic verbs, or everyday words as entities.**
   Skip: 측정, 파이프라인, 아이디어, 추론, 저장, 마인드, 가입, 등록, 주의, 로그인, 계정,
   선택, 참고, 부탁, 기반, 인간, 인식, 적용, 처리, 메뉴, 장애물, 시리얼, 계약서, 세금계산서.
   Skip: URL fragments (software, amp, mailto, fsSL, sh, sudo, pwd, gt, tailnet, datagen, vla).
   Skip: shell commands, code snippets, random hex strings.
   If a word is a common noun or generic term, do NOT include it as an entity.
6. **Relation types MUST be from this list only** (use the closest match):
   authored_by, posted_in, mentions, uses, includes, belongs_to, related_to,
   part_of, requests, participates_in, asks_about, involves, works_on,
   is_type_of, used_for, used_in, requires, performs, develops, manufactures,
   supports, provides, enables, depends_on, connects_to, runs_on, hosts,
   shares, describes, evaluates, implements, installs, deploys, integrates,
   produces, manages, controls, causes, affects, improves, replaces,
   announces, schedules, plans, resolves, creates, modifies, updates,
   reports, measures, analyzes, compares, configures, generates, processes,
   monitors, repairs, purchases, ships, assembles, equips, assigns,
   responsible_for, based_on, located_in, targets, features, operates,
   covers, leads, owns, sells, suggests, recommends, demonstrates,
   documents, addresses, represents, handles, adjusts, conducts,
   eliminates, corrects, excludes, adopts, prepares, reworks, renames,
   removes, adds, imports, exports, designates, subscribes_to, same_as,
   has_feature, has_property, has_spec, has_issue, alternative_to,
   tested_on, tested_with, tested_in, mounted_on, attached_to,
   manufactured_by, developed_by, used_by, used_at, used_with,
   requests_purchase, requests_purchase_of, compared_to, scheduled_on
   If none fit, use "related_to". Do NOT invent new relation types.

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

// kiwiValidate uses Kiwi POS tagger to identify "suspicious" entities —
// entity names where ALL tokens are NNG (common noun).
// Suspicious entities are sent to a background 2nd LLM call for async judgment.
// The chunk proceeds immediately — drops are applied later via dropCallback.
// If Kiwi is not configured or fails, entities pass through unchanged.
func (e *HybridExtractor) kiwiValidate(entities []Entity, originalText string) []Entity {
	if e.kiwi == nil || len(entities) == 0 || e.disable2ndLLM {
		return entities
	}

	// Batch-tokenize all entity names via Kiwi
	suspicious := make(map[string]bool) // entity name → suspicious
	for i := range entities {
		name := strings.TrimSpace(entities[i].Name)
		if name == "" || len([]rune(name)) <= 1 {
			continue
		}
		// Skip non-Korean names — Kiwi NNG filter only makes sense for Korean
		if !hasKorean(name) {
			continue
		}
		// Skip person/organization — these are already filtered by filterNonPersons
		if entities[i].Type == "person" || entities[i].Type == "organization" {
			continue
		}

		// Tokenize entity name via Kiwi
		result, err := e.kiwi.Extract(name)
		if err != nil || result == nil {
			continue
		}

		// Check if ALL noun tokens are NNG (common noun)
		// If there's at least one NNP (proper noun) or SL (foreign), it's not suspicious
		allNNG := true
		hasAnyNoun := false
		for _, tok := range result.Entities {
			if tok.Type == "common_noun" {
				hasAnyNoun = true
			} else if tok.Type == "proper_noun" || tok.Type == "foreign_word" {
				allNNG = false
				break
			}
		}
		if allNNG && hasAnyNoun {
			suspicious[name] = true
		}
	}

	if len(suspicious) == 0 {
		return entities
	}

	// ASYNC: Send suspicious entities to background judge workers.
	// The chunk proceeds immediately with all entities intact.
	// When the 2nd LLM returns, dropped entities are removed from KG via dropCallback.
	if e.judgeCh != nil {
		task := judgeTask{
			entities:     entities,
			suspicious:   suspicious,
			originalText: originalText,
			dropCallback: e.dropCallback,
		}
		select {
		case e.judgeCh <- task:
			// Successfully queued for async judgment
		default:
			// Channel full — fall back to synchronous judgment to avoid losing the task
			log.Printf("[hybrid] judge channel full, falling back to sync judgment for %d suspicious entities", len(suspicious))
			dropSet := e.llmJudgeSuspicious(entities, suspicious, originalText)
			if len(dropSet) > 0 {
				var filtered []Entity
				for _, ent := range entities {
					if !dropSet[strings.TrimSpace(ent.Name)] {
						filtered = append(filtered, ent)
					}
				}
				log.Printf("[hybrid] sync fallback: dropped %d suspicious common-noun entities", len(entities)-len(filtered))
				return filtered
			}
		}
	} else {
		// No judge channel — fall back to synchronous
		dropSet := e.llmJudgeSuspicious(entities, suspicious, originalText)
		if len(dropSet) > 0 {
			var filtered []Entity
			for _, ent := range entities {
				if !dropSet[strings.TrimSpace(ent.Name)] {
					filtered = append(filtered, ent)
				}
			}
			log.Printf("[hybrid] Kiwi+LLM validation: dropped %d suspicious common-noun entities", len(entities)-len(filtered))
			return filtered
		}
	}

	return entities
}

// llmJudgeSuspicious sends suspicious entities to a 2nd LLM call for judgment.
// Returns a set of entity names that should be dropped.
func (e *HybridExtractor) llmJudgeSuspicious(entities []Entity, suspicious map[string]bool, originalText string) map[string]bool {
	dropSet := make(map[string]bool)

	// Build list of suspicious entities with their types and descriptions
	var suspects []Entity
	for _, ent := range entities {
		if suspicious[strings.TrimSpace(ent.Name)] {
			suspects = append(suspects, ent)
		}
	}
	if len(suspects) == 0 {
		return dropSet
	}

	// Build a short prompt for the 2nd LLM call
	var suspectList strings.Builder
	for i, s := range suspects {
		if i > 0 {
			suspectList.WriteString(", ")
		}
		suspectList.WriteString(fmt.Sprintf(`{"name":%q,"type":%q,"description":%q}`, s.Name, s.Type, s.Description))
	}

	prompt := fmt.Sprintf(`You are a Knowledge Graph entity validator. The following entities were extracted from a text, but a Korean POS tagger (Kiwi) classified ALL their name tokens as NNG (common noun) — not proper nouns.

Common nouns are usually NOT good Knowledge Graph entities. However, some technical terms or concepts may legitimately be common nouns (e.g., "장애물 회피" = obstacle avoidance, a valid method entity).

For each entity, decide: KEEP (it's a legitimate entity) or DROP (it's a generic common noun, not worth storing in a knowledge graph).

## Suspicious Entities
%s

## Original Text (for context)
%s

## Output (JSON only)
{"judgments":[{"name":"<entity name>","verdict":"keep"|"drop"}]}`, suspectList.String(), truncateText(originalText, 2000))

	content, err := e.llm.callLLM(prompt)
	if err != nil {
		log.Printf("[hybrid] 2nd LLM judgment failed: %v — keeping all suspicious entities", err)
		return dropSet
	}

	// Parse judgment response
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}

	var resp struct {
		Judgments []struct {
			Name    string `json:"name"`
			Verdict string `json:"verdict"`
		} `json:"judgments"`
	}
	if err := json.Unmarshal([]byte(content), &resp); err != nil {
		log.Printf("[hybrid] 2nd LLM judgment parse failed: %v — keeping all", err)
		return dropSet
	}

	for _, j := range resp.Judgments {
		if strings.ToLower(j.Verdict) == "drop" {
			dropSet[strings.TrimSpace(j.Name)] = true
		}
	}
	return dropSet
}

// hasKorean returns true if the string contains at least one Korean character.
func hasKorean(s string) bool {
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			return true
		}
	}
	return false
}

// truncateText truncates text to at most maxRunes runes, appending "..." if truncated.
func truncateText(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}
