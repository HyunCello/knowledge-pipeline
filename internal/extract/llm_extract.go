package extract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// LLMExtractor extracts entities using an LLM API.
type LLMExtractor struct {
	apiBase     string
	model       string
	apiKey      string
	httpClient  *http.Client
	MaxGleaning int // number of gleaning iterations after the first pass (0 = disabled)
}

func NewLLMExtractor(apiBase, model, apiKey string) *LLMExtractor {
	return &LLMExtractor{
		apiBase:    apiBase,
		model:      model,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// SetMaxGleaning enables the gleaning loop and returns the extractor for
// chaining. n <= 0 disables gleaning.
func (e *LLMExtractor) SetMaxGleaning(n int) *LLMExtractor {
	if n < 0 {
		n = 0
	}
	e.MaxGleaning = n
	return e
}

func (e *LLMExtractor) Name() string { return "llm" }

func (e *LLMExtractor) Extract(text string) (*ExtractResult, error) {
	if e.apiBase == "" {
		return nil, fmt.Errorf("LLM extractor: API base not configured")
	}

	content, err := e.callLLM(buildExtractPrompt(text))
	if err != nil {
		return nil, err
	}
	entities := parseExtractResponse(content)

	// --- Gleaning loop ---
	if e.MaxGleaning > 0 && len(entities) > 0 {
		seen := make(map[string]bool, len(entities))
		for _, ent := range entities {
			seen[strings.ToLower(ent.Name)] = true
		}

		for i := 1; i <= e.MaxGleaning; i++ {
			gleanPrompt := buildEntityGleaningPrompt(text, entities)
			gcontent, gerr := e.callLLM(gleanPrompt)
			if gerr != nil {
				log.Printf("[gleaning] iteration %d: LLM call failed: %v", i, gerr)
				break
			}

			gents := parseExtractResponse(gcontent)

			var newEnts []Entity
			for _, ent := range gents {
				key := strings.ToLower(ent.Name)
				if !seen[key] {
					seen[key] = true
					newEnts = append(newEnts, ent)
				}
			}

			log.Printf("[gleaning] iteration %d: found %d new entities", i, len(newEnts))
			if len(newEnts) == 0 {
				break
			}
			entities = append(entities, newEnts...)
		}
	}

	return &ExtractResult{
		Entities: entities,
		Method:   "llm",
		Count:    len(entities),
	}, nil
}

// callLLM posts a prompt to the LLM chat-completions endpoint and returns
// the assistant message content. It uses temperature 0.1.
func (e *LLMExtractor) callLLM(prompt string) (string, error) {
	reqBody := map[string]any{
		"model": e.model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are an entity extraction engine. Extract entities as JSON only."},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.1,
		"max_tokens":  1024,
	}
	reqJSON, _ := json.Marshal(reqBody)

	req, err := http.NewRequest("POST", e.apiBase+"/chat/completions", bytes.NewReader(reqJSON))
	if err != nil {
		return "", fmt.Errorf("LLM request creation: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if e.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("LLM API call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("LLM API status %d: %s", resp.StatusCode, string(body[:200]))
	}

	var respData struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return "", fmt.Errorf("LLM response decode: %w", err)
	}
	if len(respData.Choices) == 0 {
		return "", nil
	}
	return respData.Choices[0].Message.Content, nil
}

// ExtractEntitiesAndRelations performs single-pass entity+relation extraction
// from a chunk using an LLM (LightRAG-style). One chunk = one LLM call.
// Returns entities and relations in a single ExtractResult.
func (e *LLMExtractor) ExtractEntitiesAndRelations(text string) (*ExtractResult, error) {
	if e.apiBase == "" {
		return nil, fmt.Errorf("LLM extractor: API base not configured")
	}

	content, err := e.callLLM(buildEntityRelationPrompt(text))
	if err != nil {
		return nil, err
	}

	entities, relations := parseEntityRelationResponse(content)

	return &ExtractResult{
		Entities:   entities,
		Relations:  relations,
		Method:     "llm",
		Count:      len(entities),
	}, nil
}

// buildEntityRelationPrompt creates a LightRAG-style prompt that extracts
// entities AND relationships from a chunk in a single LLM call.
// Output format: JSON with separate entity and relation arrays.
func buildEntityRelationPrompt(text string) string {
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

## Rules
1. "name" = short proper noun (1-5 words). "description" = 1-sentence explanation.
2. Write descriptions in the SAME LANGUAGE as the input text.
3. "subject" and "object" in relations must match entity names exactly.
4. No duplicate entities or relations.

## Input Text
%s

## Output (JSON only, no other text)
{"entities":[{"name":"김유현","type":"person","description":"AeiROBOT 로봇축구 팀장"},{"name":"SLAM","type":"method","description":"동시적 위치추정 및 지도작성 기술"}],"relations":[{"subject":"김유현","predicate":"leads","object":"AeiROBOT","description":"김유현은 AeiROBOT 팀을 이끌고 있다","confidence":0.9}]}`, text)
}

// parseEntityRelationResponse parses the combined entity+relation JSON response.
func parseEntityRelationResponse(content string) ([]Entity, []Relation) {
	content = strings.TrimSpace(content)

	// Remove markdown code blocks if present
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}

	var resp struct {
		Entities []Entity `json:"entities"`
		Relations []Relation `json:"relations"`
	}

	if err := json.Unmarshal([]byte(content), &resp); err != nil {
		log.Printf("[llm] failed to parse entity+relation response: %v", err)
		// Fallback: try as just entity array
		var entities []Entity
		if err2 := json.Unmarshal([]byte(content), &entities); err2 == nil {
			for i := range entities {
				entities[i].Source = "llm"
				entities[i].Tier = 2
				if entities[i].Confidence == 0 {
					entities[i].Confidence = 0.6
				}
			}
			return entities, nil
		}
		return nil, nil
	}

	// Set source + tier + confidence defaults
	for i := range resp.Entities {
		resp.Entities[i].Source = "llm"
		resp.Entities[i].Tier = 2
		if resp.Entities[i].Confidence == 0 {
			resp.Entities[i].Confidence = 0.6
		}
	}
	for i := range resp.Relations {
		if resp.Relations[i].Confidence == 0 {
			resp.Relations[i].Confidence = 0.5
		}
	}

	// Post-filter: remove non-person entities that slipped through
	resp.Entities = filterNonPersons(resp.Entities)

	return resp.Entities, resp.Relations
}

// filterNonPersons removes entities that are classified as "person" but are
// actually honorifics, collective terms, role-only references, or system artifacts.
// Also filters noise entities (common nouns, URL fragments, shell commands).
// This is a safety net — the LLM prompt already instructs against these, but
// LLMs don't always comply.
func filterNonPersons(entities []Entity) []Entity {
	// Korean honorifics/titles that are NOT person names
	honorifics := map[string]bool{
		"교수님": true, "대표님": true, "선생님": true, "대표": true,
		"주무관": true, "팀장님": true, "부장님": true, "사장님": true,
		"과장님": true, "차장님": true, "이사님": true, "원장님": true,
		"대표자": true, "대표님들": true, "박사님": true, "기사님": true,
		"교수님대표님": true, "택배기사님": true,
	}
	// Collective/demonstrative terms
	collective := map[string]bool{
		"사람들": true, "분들": true, "작업자들": true, "엔지니어들": true,
		"멤버들": true, "우리 대표님": true, "저희 대표님": true,
		"황족제어님들": true, "선생님들": true, "교수님들": true,
		"연구원들": true, "평가위원": true, "신규입사자 분들": true,
		"한희대 학생": true, "핸들러": true, "자문위원": true,
	}
	// Role-only references (no actual name)
	roleOnly := map[string]bool{
		"작성자": true, "참여자": true, "담당자": true, "대화 참여자": true,
		"작성자들": true, "참여자들": true, "영양사": true, "선생님": true,
		"마스터": true, "입주자": true,
	}
	// Common nouns that should not be entities
	commonNouns := map[string]bool{
		"측정": true, "파이프라인": true, "아이디어": true, "추론": true,
		"왼손": true, "저장": true, "마인드": true, "가입": true,
		"등록": true, "주의": true, "로그인": true, "계정": true,
		"선택": true, "참고": true, "부탁": true, "기반": true,
		"인간": true, "인식": true, "적용": true, "처리": true,
		"메뉴": true, "돼지국밥": true, "장애물": true, "시리얼": true,
		"계약서": true, "세금계산서": true,
	}
	// URL fragments / shell commands / code snippets
	urlFragments := map[string]bool{
		"software": true, "amp": true, "mailto": true, "fsSL": true,
		"sh": true, "sudo": true, "pwd": true, "up": true,
		"gt": true, "fromPWA": true, "tailnet": true, "pwtailscale": true,
		"datagen": true, "vla": true,
	}

	var filtered []Entity
	dropped := 0
	for _, e := range entities {
		name := strings.TrimSpace(e.Name)

		// Drop empty names
		if name == "" {
			dropped++
			continue
		}

		// Person-specific filters
		if e.Type == "person" {
			if honorifics[name] || collective[name] || roleOnly[name] {
				log.Printf("[llm] post-filter: dropped non-person %q (honorific/collective/role)", name)
				dropped++
				continue
			}
			// Check for UUID-like names
			if isUUIDLike(name) {
				log.Printf("[llm] post-filter: dropped UUID-like person %q", name)
				dropped++
				continue
			}
		}

		// Common noun filter (any type)
		if commonNouns[name] {
			log.Printf("[llm] post-filter: dropped common noun %q", name)
			dropped++
			continue
		}

		// URL fragment / shell command filter
		if urlFragments[name] {
			log.Printf("[llm] post-filter: dropped URL/code fragment %q", name)
			dropped++
			continue
		}

		// Drop random hex strings (URL tokens, hash fragments)
		if isRandomHex(name) {
			log.Printf("[llm] post-filter: dropped random hex %q", name)
			dropped++
			continue
		}

		// Drop single-char names (too ambiguous)
		if len([]rune(name)) <= 1 {
			log.Printf("[llm] post-filter: dropped single-char entity %q", name)
			dropped++
			continue
		}

		filtered = append(filtered, e)
	}
	if dropped > 0 {
		log.Printf("[llm] post-filter: removed %d noise entities", dropped)
	}
	return filtered
}

// isRandomHex checks if a string is a random hex/base64 fragment (URL tokens, etc.)
// Catches things like "hWUjF", "RHZuaTFHbGN", "MWxOcytiZz"
func isRandomHex(s string) bool {
	// Only check short strings (3-20 chars) that are all alphanumeric
	// and have no Korean characters
	if len(s) < 5 || len(s) > 20 {
		return false
	}
	hasKorean := false
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			hasKorean = true
			break
		}
	}
	if hasKorean {
		return false
	}
	// Check if it's mixed case alphanumeric with no spaces (typical of tokens)
	hasUpper := false
	hasLower := false
	hasDigit := false
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			hasUpper = true
		} else if r >= 'a' && r <= 'z' {
			hasLower = true
		} else if r >= '0' && r <= '9' {
			hasDigit = true
		} else {
			return false // has special char — not a token
		}
	}
	// Random tokens typically have mixed case + digits, no vowels pattern
	// Be conservative: only drop if it looks like a random string (mixed case + digit, 5+ chars)
	return hasUpper && hasLower && hasDigit && len(s) >= 5
}

// isUUIDLike checks if a string looks like a UUID or hash.
func isUUIDLike(s string) bool {
	// UUID format: 8-4-4-4-12 hex
	if len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' {
		return true
	}
	// Short hash: 7-8 hex chars
	if len(s) >= 7 && len(s) <= 40 {
		allHex := true
		for _, c := range s {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				allHex = false
				break
			}
		}
		if allHex {
			return true
		}
	}
	return false
}

// buildExtractPrompt creates the extraction prompt (entity-only, legacy).
func buildExtractPrompt(text string) string {
	return fmt.Sprintf(`Extract named entities from the following text. Return as JSON array:
[{"name": "entity_name", "type": "person|org|concept|tech|event", "description": "brief description"}]

Text:
%s

Return ONLY the JSON array, no other text.`, text)
}

// parseExtractResponse parses the LLM JSON response.
func parseExtractResponse(content string) []Entity {
	// Try to extract JSON array from response
	content = strings.TrimSpace(content)

	// Remove markdown code blocks if present
	if strings.HasPrefix(content, "```") {
		// Find first newline after ```
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}

	var entities []Entity
	if err := json.Unmarshal([]byte(content), &entities); err != nil {
		// Try wrapping in array
		wrapped := "[" + content + "]"
		json.Unmarshal([]byte(wrapped), &entities)
	}

	// Set source + tier + confidence
	for i := range entities {
		entities[i].Source = "llm"
		entities[i].Tier = 2
		if entities[i].Confidence == 0 {
			entities[i].Confidence = 0.6
		}
	}

	return entities
}

// buildEntityGleaningPrompt constructs the "did you miss anything?" prompt
// for the entity gleaning loop. It shows the original text and the entities
// already extracted, then asks the LLM to return only ADDITIONAL entities
// not already in the list.
//
// (Named buildEntityGleaningPrompt rather than buildGleaningPrompt because
// the relation extractor in the same package already defines a
// buildGleaningPrompt with a different signature, and Go does not support
// function overloading.)
func buildEntityGleaningPrompt(text string, existing []Entity) string {
	var existingList strings.Builder
	existingList.WriteString("[")
	for i, e := range existing {
		if i > 0 {
			existingList.WriteString(", ")
		}
		fmt.Fprintf(&existingList, "%q", e.Name)
	}
	existingList.WriteString("]")

	return fmt.Sprintf(`You previously extracted named entities from the text below. Here are the entities already extracted:
%s

Are there any ADDITIONAL named entities in the text that are NOT in the list above? Return only NEW entities that are not already listed.

Text:
%s

Return as JSON array:
[{"name": "entity_name", "type": "person|org|concept|tech|event", "description": "brief description"}]

Rules:
- Only return entities NOT already in the extracted list
- Do NOT repeat entities already extracted
- If there are no new entities, return an empty array []
- Return ONLY the JSON array, no other text`, existingList.String(), text)
}
