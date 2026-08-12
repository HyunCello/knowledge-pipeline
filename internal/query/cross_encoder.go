package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// CrossEncoderReranker is a reranker that calls a local cross-encoder model
// (bge-reranker-v2-m3) via HTTP. Unlike the LLM-based Reranker, this uses a
// dedicated cross-encoder model that jointly encodes query+document pairs
// and outputs relevance scores directly — no LLM prompt needed.
//
// Inspired by Hindsight's TEMPR neural reranking (arxiv 2512.12818, §4.2.4):
//   Rfinal = argsort_{f∈RRF} CE(Q,f)
//
// The cross-encoder server must be running (e.g., reranker-server on :9997).
// If the server is unavailable, Rerank falls back to the original order.
type CrossEncoderReranker struct {
	serverURL  string
	httpClient *http.Client
}

// NewCrossEncoderReranker creates a reranker that calls a local cross-encoder
// server. serverURL should be like "http://localhost:9997".
func NewCrossEncoderReranker(serverURL string) *CrossEncoderReranker {
	return &CrossEncoderReranker{
		serverURL:  serverURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// Rerank reorders the given results by cross-encoder relevance scores.
// Takes the top min(topN, len(results)) candidates, sends query+doc pairs
// to the cross-encoder server, and returns the reordered slice with
// normalized scores (0-1).
//
// On any error (server unavailable, parse failure), falls back to the
// original order and returns the error.
func (r *CrossEncoderReranker) Rerank(query string, results []model.SearchResult, topN int) ([]model.SearchResult, error) {
	if len(results) == 0 || topN <= 0 {
		return results, nil
	}

	n := topN
	if n > len(results) {
		n = len(results)
	}
	candidates := results[:n]

	// Build documents list from candidate content
	documents := make([]string, len(candidates))
	for i, c := range candidates {
		// Truncate content to avoid excessive payload
		content := c.Content
		if len(content) > 500 {
			content = content[:500]
		}
		documents[i] = content
	}

	// Call cross-encoder server
	scores, err := r.callRerank(query, documents)
	if err != nil {
		log.Printf("[cross-encoder] rerank failed, using original order: %v", err)
		return candidates, err
	}

	// Create indexed slice for sorting
	type scored struct {
		idx   int
		score float64
	}
	scoredList := make([]scored, len(candidates))
	for i := range candidates {
		s := 0.0
		if i < len(scores) {
			s = scores[i]
		}
		scoredList[i] = scored{idx: i, score: s}
	}

	// Sort by score descending
	sort.SliceStable(scoredList, func(i, j int) bool {
		return scoredList[i].score > scoredList[j].score
	})

	// Build reranked results with normalized scores
	// Cross-encoder logits can be any range; normalize to 0-1 via min-max
	minScore := scoredList[len(scoredList)-1].score
	maxScore := scoredList[0].score
	rangeScore := maxScore - minScore
	if rangeScore < 0.001 {
		rangeScore = 0.001
	}

	reranked := make([]model.SearchResult, 0, len(candidates))
	for i, s := range scoredList {
		item := candidates[s.idx]
		// Normalize to 0-1
		item.Score = (s.score - minScore) / rangeScore
		// Add rerank metadata
		if item.Metadata == nil {
			item.Metadata = make(map[string]any)
		}
		item.Metadata["rerank_score"] = s.score
		item.Metadata["rerank_rank"] = i + 1
		reranked = append(reranked, item)
	}

	log.Printf("[cross-encoder] query=%q candidates=%d reranked=%d", query, len(candidates), len(reranked))
	return reranked, nil
}

// callRerank calls the cross-encoder server's /rerank endpoint.
func (r *CrossEncoderReranker) callRerank(query string, documents []string) ([]float64, error) {
	reqBody := map[string]any{
		"query":     query,
		"documents": documents,
	}
	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	url := r.serverURL + "/rerank"
	req, err := http.NewRequest("POST", url, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hyuncello-kg/0.1.0")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		preview := string(body)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return nil, fmt.Errorf("API status %d: %s", resp.StatusCode, preview)
	}

	var respData struct {
		Scores        []float64 `json:"scores"`
		RankedIndices []int     `json:"ranked_indices"`
		RankedScores  []float64 `json:"ranked_scores"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&respData); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if len(respData.Scores) == 0 {
		return nil, fmt.Errorf("empty scores in response")
	}
	return respData.Scores, nil
}

// IsAvailable checks if the cross-encoder server is running and ready.
func (r *CrossEncoderReranker) IsAvailable() bool {
	req, err := http.NewRequest("GET", r.serverURL+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var health struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		return false
	}
	return health.Status == "ok"
}
