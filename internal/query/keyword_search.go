package query

import (
	"fmt"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// KeywordSearch performs keyword search over chunk content.
// When the backend provides BM25 scores (Neo4j fulltext), uses them directly.
// Otherwise (DuckDB), falls back to Go-side BM25 scoring.
func KeywordSearch(gs store.GraphStore, query string, topK int) ([]model.SearchResult, error) {
	ss, ok := gs.(store.SearchStore)
	if !ok {
		return nil, fmt.Errorf("keyword search requires SearchStore")
	}

	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	candidates, err := ss.SearchVDBByKeywords(keywords, topK)
	if err != nil {
		return nil, fmt.Errorf("keyword search: %w", err)
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	var results []model.SearchResult
	for _, c := range candidates {
		// Use native BM25 score from the backend if available (Neo4j fulltext).
		// For DuckDB (Score=0), the Go BM25 fallback is used.
		score := c.Score
		if score == 0 {
			score = goBM25Fallback(c.Content, keywords, c.DocLen, len(candidates))
		}

		metadata := map[string]any{
			"chunk_id":   c.ChunkID,
			"doc_id":     c.DocID,
			"source_uri": c.SourceURI,
			"doc_len":    c.DocLen,
		}
		r := model.SearchResult{
			DocID:    c.DocID,
			Content:  c.Content,
			Score:    score,
			Source:   "keyword",
			Metadata: metadata,
		}
		if r.DocID == "" {
			r.DocID = c.ChunkID
		}
		results = append(results, r)
	}

	// Sort by score descending (insertion sort for small N)
	for i := 1; i < len(results); i++ {
		for j := i; j > 0 && results[j].Score > results[j-1].Score; j-- {
			results[j], results[j-1] = results[j-1], results[j]
		}
	}

	if len(results) > topK {
		results = results[:topK]
	}

	return results, nil
}

// goBM25Fallback is a simplified BM25 score for backends that don't provide
// native BM25 (e.g., DuckDB CONTAINS). Uses the same formula as before but
// with a fixed IDF approximation.
func goBM25Fallback(content string, keywords []string, docLen int, N int) float64 {
	if docLen == 0 {
		docLen = 1
	}
	avgDocLen := float64(docLen) // approximation: use this doc's length as average
	if N == 0 {
		N = 1
	}

	const (
		k1 = 1.5
		b  = 0.75
	)

	contentLower := toLowerASCII(content)
	var score float64
	for _, kw := range keywords {
		kwLower := toLowerASCII(kw)
		tf := countSubstring(contentLower, kwLower)
		if tf == 0 {
			continue
		}
		n := 1
		_ = n // simplified IDF: term appears in at least 1 doc
		idf := 1.0
		numerator := float64(tf) * (k1 + 1)
		denominator := float64(tf) + k1*(1-b+b*float64(docLen)/avgDocLen)
		score += idf * numerator / denominator
	}
	return score
}

func toLowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func countSubstring(s, substr string) int {
	if len(substr) == 0 {
		return 0
	}
	count := 0
	for {
		idx := indexOf(s, substr)
		if idx < 0 {
			break
		}
		count++
		s = s[idx+len(substr):]
	}
	return count
}

func indexOf(s, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
