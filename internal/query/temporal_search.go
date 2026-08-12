package query

import (
	"fmt"
	"log"
	"time"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// TemporalSearch performs temporal retrieval — filtering nodes by valid_from/valid_to
// overlap with a parsed date range from the query.
//
// This is the 4th retrieval channel (alongside graph, vector, keyword), inspired by
// Hindsight's TEMPR temporal retrieval (arxiv 2512.12818, §4.2.2).
//
// Pipeline:
//  1. Parse temporal expression from query (Korean/English date expressions)
//  2. If found, query nodes whose valid_from/valid_to overlap the range
//  3. Score by temporal proximity to query range midpoint
//
// Returns (results, true) if a temporal expression was found and search was executed.
// Returns (nil, false) if no temporal expression was found (caller should skip this channel).
func TemporalSearch(gs store.GraphStore, query string, topK int) ([]model.SearchResult, bool) {
	// Step 1: Parse temporal expression
	tr, found := ParseTemporalExpression(query)
	if !found || !tr.IsValid() {
		return nil, false
	}

	log.Printf("[temporal] parsed range: %s (raw=%q)", tr.FormatDateRange(), tr.Raw)

	// Step 2: Query nodes by time range
	ss, ok := gs.(store.SearchStore)
	if !ok {
		log.Printf("[temporal] store does not implement SearchStore, skipping")
		return nil, false
	}

	startStr := tr.Start.Format("2006-01-02")
	endStr := tr.End.Format("2006-01-02")

	matches, err := ss.SearchNodesByTimeRange(startStr, endStr, topK)
	if err != nil {
		log.Printf("[temporal] search error: %v", err)
		return nil, true // found expression but search failed — still report "found"
	}

	// Step 3: Convert to SearchResult
	results := make([]model.SearchResult, 0, len(matches))
	for _, m := range matches {
		score := m.Score
		if score == 0 {
			score = 0.5 // default neutral if no proximity score
		}
		// Temporal results are nodes from the KG — classify by source provenance
		epistemic := epistemicLabelFromSource(m.Source)
		r := model.SearchResult{
			DocID:   m.ID,
			Content: fmt.Sprintf("[temporal:%s] %s", m.Type, m.Description),
			Score:   score,
			Source:  "temporal",
			Metadata: map[string]any{
				"node_id":     m.ID,
				"type":        m.Type,
				"category":    m.Category,
				"source":       m.Source,
				"epistemic":    epistemic,
				"temporal_raw": tr.Raw,
				"date_range":   tr.FormatDateRange(),
			},
		}
		results = append(results, r)
	}

	log.Printf("[temporal] found %d results for range %s", len(results), tr.FormatDateRange())
	return results, true
}

// HasTemporalExpression is a quick check to see if the query contains a temporal
// expression, without doing the full parse. Used by the pipeline to decide whether
// to launch the temporal channel.
func HasTemporalExpression(query string) bool {
	_, found := ParseTemporalExpression(query)
	return found
}

// TemporalRangeMidpoint returns the midpoint of the parsed temporal range,
// or time.Now() if no temporal expression is found.
func TemporalRangeMidpoint(query string) time.Time {
	tr, found := ParseTemporalExpression(query)
	if !found || !tr.IsValid() {
		return time.Now().UTC()
	}
	return tr.Start.Add(tr.End.Sub(tr.Start) / 2)
}
