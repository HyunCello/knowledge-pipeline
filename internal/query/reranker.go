package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// Reranker is an LLM-based reranker that reorders search results by relevance
// to the query using an OpenAI-compatible chat completions endpoint.
type Reranker struct {
	apiBase    string
	model      string
	apiKey     string
	httpClient *http.Client
}

// NewReranker creates a reranker backed by an LLM API. The HTTP client uses a
// 60-second timeout to bound latency on slow endpoints.
func NewReranker(apiBase, model, apiKey string) *Reranker {
	return &Reranker{
		apiBase:    apiBase,
		model:      model,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// Rerank reorders the given results by LLM-judged relevance to the query.
// It takes the top min(topN, len(results)) candidates (already RRF-sorted),
// asks the LLM to rank them, and returns the reordered slice with linearly
// decaying scores (1.0, 0.9, 0.8, ...). On any LLM or parse failure it falls
// back to the original order and returns the error.
func (r *Reranker) Rerank(query string, results []model.SearchResult, topN int) ([]model.SearchResult, error) {
	if len(results) == 0 || topN <= 0 {
		return results, nil
	}

	n := topN
	if n > len(results) {
		n = len(results)
	}
	candidates := results[:n]

	systemMsg := "You are a search relevance reranker. Given a query and a list of candidate passages, you rank them by relevance to the query. You output ONLY a JSON array of integers representing the candidate indices in order of most-relevant to least-relevant. No explanation, no markdown, no other text."
	userMsg := buildRerankPrompt(query, candidates)

	content, err := r.callLLM(systemMsg, userMsg)
	if err != nil {
		return results, fmt.Errorf("rerank LLM call: %w", err)
	}

	order, err := parseRerankResponse(content, n)
	if err != nil {
		return results, fmt.Errorf("rerank parse: %w", err)
	}

	reranked := make([]model.SearchResult, 0, len(order))
	for i, idx := range order {
		if idx < 0 || idx >= len(candidates) {
			// Out-of-range index — skip (defensive).
			continue
		}
		item := candidates[idx]
		// Linear decay: 1.0, 0.9, 0.8, ...
		item.Score = 1.0 - 0.1*float64(i)
		reranked = append(reranked, item)
	}

	// If the LLM dropped some indices, append the remaining candidates in
	// their original order so we never lose results.
	if len(reranked) < len(candidates) {
		seen := make(map[int]bool, len(order))
		for _, idx := range order {
			if idx >= 0 && idx < len(candidates) {
				seen[idx] = true
			}
		}
		for i, item := range candidates {
			if seen[i] {
				continue
			}
			item.Score = 1.0 - 0.1*float64(len(reranked))
			if item.Score < 0 {
				item.Score = 0
			}
			reranked = append(reranked, item)
		}
	}

	log.Printf("[rerank] query=%q candidates=%d reranked=%d", query, len(candidates), len(reranked))
	return reranked, nil
}

// buildRerankPrompt constructs the user prompt listing each candidate with its
// index, source, and truncated content.
func buildRerankPrompt(query string, candidates []model.SearchResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Query: %s\n\n", query)
	fmt.Fprintf(&b, "Candidates (%d total):\n", len(candidates))
	for i, c := range candidates {
		content := c.Content
		if len(content) > 200 {
			content = content[:200] + "..."
		}
		source := c.Source
		if source == "" {
			source = "unknown"
		}
		fmt.Fprintf(&b, "[%d] (source: %s) %s\n", i, source, content)
	}
	b.WriteString("\nRank the candidates above by relevance to the query.\n")
	b.WriteString("Return ONLY a JSON array of integers (the indices in brackets), ordered from most to least relevant.\n")
	b.WriteString("Example: [0, 3, 1, 2]\n")
	b.WriteString("Do not include any other text, explanation, or markdown.\n")
	return b.String()
}

// callLLM posts a chat completion request to the OpenAI-compatible endpoint
// and returns the assistant message content. Uses temperature 0.0 for
// deterministic ranking.
func (r *Reranker) callLLM(systemMsg, userMsg string) (string, error) {
	reqBody := map[string]any{
		"model": r.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemMsg},
			{"role": "user", "content": userMsg},
		},
		"temperature": 0.0,
		"max_tokens":  1024,
	}
	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequest("POST", r.apiBase+"/chat/completions", bytes.NewReader(reqJSON))
	if err != nil {
		return "", fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")
	if r.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.apiKey)
	}

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("API call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		preview := string(body)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return "", fmt.Errorf("API status %d: %s", resp.StatusCode, preview)
	}

	var respData struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if len(respData.Choices) == 0 {
		return "", fmt.Errorf("empty choices in response")
	}
	return respData.Choices[0].Message.Content, nil
}

// parseRerankResponse extracts the JSON array of indices from the LLM output,
// tolerating markdown code-block wrapping and surrounding text. Returns an
// error if the array is missing, empty, or contains non-integer values.
func parseRerankResponse(content string, expected int) ([]int, error) {
	content = strings.TrimSpace(content)

	// Strip markdown code fences if present (``` or ```json).
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}

	// If there's surrounding text, try to isolate the JSON array.
	if !strings.HasPrefix(content, "[") {
		if start := strings.Index(content, "["); start != -1 {
			if end := strings.LastIndex(content, "]"); end != -1 && end > start {
				content = content[start : end+1]
			}
		}
	}

	var order []int
	if err := json.Unmarshal([]byte(content), &order); err != nil {
		return nil, fmt.Errorf("parse JSON array: %w (content: %q)", err, truncate(content, 200))
	}
	if len(order) == 0 {
		return nil, fmt.Errorf("empty index array in response")
	}
	return order, nil
}
