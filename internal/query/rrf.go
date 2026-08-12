package query

import "github.com/hyuncello/kg/internal/model"

// Source weights for RRF — graph and vector are primary, keyword is supplementary,
// temporal is a specialized channel (only active for time-aware queries).
// Temporal gets a higher weight because it provides precise time-range filtering
// that other channels cannot — when a user asks "작년에", temporal results are
// the most relevant.
var sourceWeights = map[string]float64{
	"graph":    0.25,
	"vector":   0.25,
	"keyword":  0.15,
	"temporal": 0.35,
}

// RRFMerge combines multiple ranked result lists using weighted Reciprocal Rank Fusion.
// k is the smoothing constant (default 60).
// Each input list is a slice of SearchResult already sorted by score (descending).
// Source weights: graph=0.4, vector=0.4, keyword=0.2
// Returns a merged list sorted by RRF score (descending).
func RRFMerge(resultLists [][]model.SearchResult, k int) []model.SearchResult {
	if k <= 0 {
		k = 60
	}

	// Map: doc_id -> accumulated RRF score + metadata
	type entry struct {
		score   float64
		result  model.SearchResult
		sources map[string]bool
	}
	entries := make(map[string]*entry)

	for _, list := range resultLists {
		for rank, r := range list {
			// Weighted RRF: multiply by source weight
			weight := sourceWeights[r.Source]
			if weight == 0 {
				weight = 1.0 / float64(len(sourceWeights)) // fallback: equal weight
			}
			rrfContrib := weight / float64(k+rank+1)

			docID := r.DocID
			if docID == "" {
				docID = r.Content // fallback: use content as key
			}
			if e, ok := entries[docID]; ok {
				e.score += rrfContrib
				e.sources[r.Source] = true
				// Keep the higher-scoring result's content
				if r.Score > e.result.Score {
					e.result = r
				}
			} else {
				entries[docID] = &entry{
					score:   rrfContrib,
					result:  r,
					sources: map[string]bool{r.Source: true},
				}
			}
		}
	}

	// Sort by RRF score descending
	results := make([]model.SearchResult, 0, len(entries))
	for _, e := range entries {
		e.result.Score = e.score
		if len(e.sources) > 0 {
			sources := make([]string, 0, len(e.sources))
			for s := range e.sources {
				sources = append(sources, s)
			}
			e.result.Metadata["rrf_sources"] = sources
		}
		results = append(results, e.result)
	}

	// Simple sort by score descending
	for i := 0; i < len(results); i++ {
		for j := i + 1; j < len(results); j++ {
			if results[j].Score > results[i].Score {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	return results
}
