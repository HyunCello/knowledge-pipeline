package query

import (
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// VectorSearch performs vector similarity search.
// Vector results are chunks of source documents, so they are classified as
// "fact" (extracted from source) in the epistemic framework.
func VectorSearch(vs store.VectorStore, query string, topK int) ([]model.SearchResult, error) {
	results, err := vs.Search(query, topK)
	if err != nil {
		return nil, err
	}
	merged := mergeByParentWindow(results)
	// Add epistemic label to vector results — chunks are source-extracted facts
	for i := range merged {
		if merged[i].Metadata == nil {
			merged[i].Metadata = make(map[string]any)
		}
		merged[i].Metadata["epistemic"] = "fact"
	}
	return merged, nil
}

// VectorSearchByEmbedding performs vector search with a pre-computed embedding.
func VectorSearchByEmbedding(vs store.VectorStore, embedding []float32, topK int) ([]model.SearchResult, error) {
	results, err := vs.SearchByEmbedding(embedding, topK)
	if err != nil {
		return nil, err
	}
	return mergeByParentWindow(results), nil
}

// mergeByParentWindow merges sub-chunks that belong to the same parent window (DocID).
// When a parent window is split into multiple sub-chunks (content > 800 chars),
// each sub-chunk gets its own embedding. This function merges them back:
// - Groups results by DocID (parent window ID)
// - Keeps the highest-scoring sub-chunk as the representative
// - Concatenates content from all sub-chunks in chunk_index order
// - Aggregates metadata (chunk_ids, chunk_indices)
func mergeByParentWindow(results []model.SearchResult) []model.SearchResult {
	if len(results) <= 1 {
		return results
	}

	type windowGroup struct {
		bestResult  model.SearchResult
		allChunks   []model.SearchResult
		chunkIDs    []string
		chunkIdxs   []int
		totalScore  float64
	}

	groups := make(map[string]*windowGroup)
	order := make([]string, 0) // preserve first-seen order

	for _, r := range results {
		docID := r.DocID
		if docID == "" {
			// No DocID — treat each result as its own group
			docID = r.Content
		}

		g, exists := groups[docID]
		if !exists {
			g = &windowGroup{bestResult: r}
			groups[docID] = g
			order = append(order, docID)
		}
		g.allChunks = append(g.allChunks, r)
		g.totalScore += r.Score

		chunkID, _ := r.Metadata["chunk_id"].(string)
		if chunkID != "" {
			g.chunkIDs = append(g.chunkIDs, chunkID)
		}
		chunkIdx, _ := r.Metadata["chunk_index"].(int)
		g.chunkIdxs = append(g.chunkIdxs, chunkIdx)

		// Keep the highest-scoring sub-chunk as representative
		if r.Score > g.bestResult.Score {
			g.bestResult = r
		}
	}

	// Build merged results
	merged := make([]model.SearchResult, 0, len(groups))
	for _, docID := range order {
		g := groups[docID]
		if len(g.allChunks) == 1 {
			// Single chunk — no merge needed
			merged = append(merged, g.bestResult)
			continue
		}

		// Multiple sub-chunks — merge content in chunk_index order
		// Sort allChunks by chunk_index
		sortedChunks := make([]model.SearchResult, len(g.allChunks))
		copy(sortedChunks, g.allChunks)
		for i := 1; i < len(sortedChunks); i++ {
			for j := i; j > 0; j-- {
				ciPrev, _ := sortedChunks[j-1].Metadata["chunk_index"].(int)
				ciCur, _ := sortedChunks[j].Metadata["chunk_index"].(int)
				if ciCur < ciPrev {
					sortedChunks[j], sortedChunks[j-1] = sortedChunks[j-1], sortedChunks[j]
				}
			}
		}

		// Concatenate content
		var content string
		for _, c := range sortedChunks {
			if content != "" {
				content += "\n"
			}
			content += c.Content
		}

		g.bestResult.Content = content
		g.bestResult.Score = g.totalScore // sum of sub-chunk scores
		if g.bestResult.Metadata == nil {
			g.bestResult.Metadata = make(map[string]any)
		}
		g.bestResult.Metadata["merged_chunk_ids"] = g.chunkIDs
		g.bestResult.Metadata["merged_count"] = len(g.allChunks)
		merged = append(merged, g.bestResult)
	}

	// Re-sort by merged score descending
	for i := 1; i < len(merged); i++ {
		for j := i; j > 0 && merged[j].Score > merged[j-1].Score; j-- {
			merged[j], merged[j-1] = merged[j-1], merged[j]
		}
	}

	return merged
}
