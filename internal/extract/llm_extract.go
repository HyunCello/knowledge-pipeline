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
		httpClient: &http.Client{Timeout: 30 * time.Second},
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
	return fmt.Sprintf(`You are a Knowledge Graph Specialist. Extract entities and relationships from the input text.

CRITICAL RULES FOR "name" FIELD:
- The "name" MUST be the SHORT entity name as it appears in the text (1-5 words max).
- DO NOT write a full sentence or description in the "name" field.
- The "name" is the proper noun, technical term, or person name — NOT an explanation.
- Examples of GOOD names: "김유현", "AeiROBOT", "SLAM", "Isaac Sim", "GLM-5.2"
- Examples of BAD names: "김유현에게 순서를 기타려야 한다고 말한 대화 참여자", "로봇 아키텍처 및 Jetson을 기획하는 기업"
- The "description" field is where you write the longer explanation.

SPECIAL RULES FOR SLACK CONVERSATIONS:
- The text uses [author_name] tags to mark who said each message. Use the name inside [brackets] as the person's "name" field.
- Example: "[김유현] 내일 회의 잡았어" → extract person entity with name="김유현"
- Mentions appear as @name (e.g., @도현구). Use the name after @ as the person's "name" field.
- DO NOT extract raw Slack user IDs (e.g., U081FQT6ZB5, U081V8UAZ35) as entities. If you see such IDs, skip them.
- DO NOT extract channel markers like [채널: ...] as entities.

Write ALL descriptions in the SAME LANGUAGE as the input text. If the input is Korean, write descriptions in Korean. If English, write in English.

---Entity Types---
- person: Human individuals (use their actual name as "name"). Do NOT classify robot software packages, ROS nodes, or bot accounts as person.
  Do NOT classify generic references, honorifics, or demonstratives as person. Examples of what is NOT a person:
  - "사람들", "분들", "교수님", "대표님", "선생님", "저희 대표님", "우리 대표님", "엔지니어", "작업자들"
  - "준우야", "준우라", "친구인데", "사용자와" (these are sentence fragments, not names)
  - "황족제어님들", "선생님이 사람" (descriptive phrases, not names)
  If you cannot identify a specific person's actual name, do NOT create a person entity.
- organization: Companies, institutions, groups (use the org name as "name")
- location: Geographic places (use the place name as "name")
- event: Occurrences, incidents, meetings (use the event name as "name")
- concept: Abstract ideas, theories (use the term as "name")
- method: Procedures, techniques, algorithms (use the method name as "name")
- content: Creative or informational works (use the title as "name")
- artifact: Physical or digital objects, software packages, tools, ROS nodes, robot components (use the product/tool name as "name")
- other: If no type fits

IMPORTANT: Robot software packages (e.g., alice4_main, alice_vision, heroehs_state_estimator, alice_simulation) are artifacts, NOT persons.

---Instructions---
1. Extract clearly defined entities. The "name" must be the SHORT name from the text.
2. For each entity: "name" = short name (1-5 words), "type" = type, "description" = 1-sentence explanation.
3. Extract direct relationships between entities.
4. For each relationship: "subject" and "object" must be entity names from the entity list.
5. Only extract relationships whose subject and object are both in the extracted entity list.
6. Avoid duplicate entities and relationships.
7. Write ALL descriptions in the SAME LANGUAGE as the input text.
8. Use the [author_name] tag as the person's name. Use @mentioned_name as the person's name.
9. Skip raw Slack IDs (U + alphanumeric), channel markers, and timestamps as entities.

---Input Text---
%s

---Output Format---
Return ONLY a JSON object:
{
  "entities": [
    {"name": "김유현", "type": "person", "description": "AeiROBOT 로봇축구 팀장"},
    {"name": "SLAM", "type": "method", "description": "동시적 위치추정 및 지도작성 기술"}
  ],
  "relations": [
    {"subject": "김유현", "predicate": "leads", "object": "AeiROBOT", "description": "김유현은 AeiROBOT 팀을 이끌고 있다", "confidence": 0.9}
  ]
}

Return ONLY the JSON object, no other text.`, text)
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

	return resp.Entities, resp.Relations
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
