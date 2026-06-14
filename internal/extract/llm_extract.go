package extract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// LLMExtractor extracts entities using an LLM API.
type LLMExtractor struct {
	apiBase    string
	model      string
	apiKey     string
	httpClient *http.Client
}

func NewLLMExtractor(apiBase, model, apiKey string) *LLMExtractor {
	return &LLMExtractor{
		apiBase: apiBase,
		model:   model,
		apiKey:  apiKey,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (e *LLMExtractor) Name() string { return "llm" }

func (e *LLMExtractor) Extract(text string) (*ExtractResult, error) {
	if e.apiBase == "" {
		return nil, fmt.Errorf("LLM extractor: API base not configured")
	}

	prompt := buildExtractPrompt(text)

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
		return nil, fmt.Errorf("LLM request creation: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if e.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LLM API call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("LLM API status %d: %s", resp.StatusCode, string(body[:200]))
	}

	var respData struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return nil, fmt.Errorf("LLM response decode: %w", err)
	}

	if len(respData.Choices) == 0 {
		return &ExtractResult{Entities: nil, Method: "llm", Count: 0}, nil
	}

	content := respData.Choices[0].Message.Content
	entities := parseExtractResponse(content)

	return &ExtractResult{
		Entities: entities,
		Method:   "llm",
		Count:    len(entities),
	}, nil
}

// buildExtractPrompt creates the extraction prompt.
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
