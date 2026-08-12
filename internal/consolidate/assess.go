package consolidate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Assessment is the LLM's classification of how new evidence relates
// to an existing entity description. Mirrors Hindsight's opinion reinforcement
// (arxiv 2512.12818, §5.5, eq. 26).
type Assessment string

const (
	AssessReinforce   Assessment = "reinforce"
	AssessWeaken      Assessment = "weaken"
	AssessContradict  Assessment = "contradict"
	AssessNeutral     Assessment = "neutral"
	AssessDuplicate   Assessment = "duplicate" // near-identical, merge
)

// LLMAssessor calls the LLM to classify the relationship between a new
// description and an existing one. This is the "Assess" step from Hindsight's
// opinion reinforcement (eq. 25-26).
type LLMAssessor struct {
	apiBase  string
	model    string
	apiKey   string
	client   *http.Client
}

// NewLLMAssessor creates a new LLM assessor for contradiction detection.
func NewLLMAssessor(apiBase, model, apiKey string) *LLMAssessor {
	return &LLMAssessor{
		apiBase: apiBase,
		model:   model,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// Assess compares a new description against an existing one and returns
// the relationship classification. This is a single LLM call.
//
// The prompt asks the LLM to classify as:
//   - "duplicate": the two descriptions are near-identical (same fact, different wording)
//   - "reinforce": the new info supports/strengthens the existing description
//   - "weaken": the new info partially undermines the existing description
//   - "contradict": the new info directly contradicts the existing description
//   - "neutral": the new info is unrelated or independent
func (a *LLMAssessor) Assess(entityName, existingDesc, newDesc string) (Assessment, error) {
	if a.apiBase == "" {
		return AssessNeutral, fmt.Errorf("LLM API base not configured")
	}

	prompt := fmt.Sprintf(`You are a knowledge graph consolidation engine. Compare two descriptions of the same entity and classify their relationship.

Entity: %s

EXISTING description:
%s

NEW description:
%s

Classify the relationship as exactly one of:
- "duplicate": near-identical content (same fact, different wording) — should be merged
- "reinforce": new info supports or adds detail to the existing description
- "weaken": new info partially undermines or qualifies the existing description
- "contradict": new info directly contradicts the existing description
- "neutral": new info is unrelated or independent of the existing description

Respond with ONLY the classification word, nothing else.`, entityName, existingDesc, newDesc)

	reqBody := map[string]any{
		"model": a.model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are a knowledge graph consolidation engine. Classify description relationships precisely."},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.0,
		"max_tokens":   20,
	}
	jsonBody, _ := json.Marshal(reqBody)

	url := a.apiBase + "/chat/completions"
	req, err := http.NewRequest("POST", url, bytes.NewReader(jsonBody))
	if err != nil {
		return AssessNeutral, fmt.Errorf("create assess request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if a.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.apiKey)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return AssessNeutral, fmt.Errorf("assess API call: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return AssessNeutral, fmt.Errorf("read assess response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return AssessNeutral, fmt.Errorf("assess API error %d: %s", resp.StatusCode, string(body))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &chatResp); err != nil {
		return AssessNeutral, fmt.Errorf("parse assess response: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return AssessNeutral, fmt.Errorf("empty assess response")
	}

	raw := chatResp.Choices[0].Message.Content
	// Parse — the LLM should return just the word, but be tolerant of extra text
	raw = normalizeAssessment(raw)
	return parseAssessment(raw), nil
}

func normalizeAssessment(s string) string {
	// Lowercase, trim, take first word
	s = toLower(s)
	s = trimSpace(s)
	// Take first word if there's a space
	for i, c := range s {
		if c == ' ' || c == '\n' || c == '.' || c == ',' || c == '"' {
			return s[:i]
		}
	}
	return s
}

func parseAssessment(s string) Assessment {
	switch s {
	case "duplicate":
		return AssessDuplicate
	case "reinforce":
		return AssessReinforce
	case "weaken":
		return AssessWeaken
	case "contradict":
		return AssessContradict
	default:
		return AssessNeutral
	}
}

// toLower converts ASCII uppercase to lowercase (avoids strings import).
func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// trimSpace removes leading/trailing whitespace.
func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && (s[start] == ' ' || s[start] == '\n' || s[start] == '\t' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\n' || s[end-1] == '\t' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}
