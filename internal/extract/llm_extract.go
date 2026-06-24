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
