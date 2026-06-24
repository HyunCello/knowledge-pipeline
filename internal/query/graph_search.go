package query

import (
	"fmt"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// GraphSearch searches the knowledge graph by finding matching nodes
// and their 1-hop and 2-hop neighbors via edges.
func GraphSearch(gs store.GraphStore, query string, topK int) ([]model.SearchResult, error) {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	ss, ok := gs.(store.SearchStore)
	if !ok {
		return nil, fmt.Errorf("graph search requires SearchStore")
	}

	return graphSearchDirect(ss, keywords, topK)
}

// GraphSearchWithDepth searches the knowledge graph with configurable hop depth.
// depth=1: 1-hop only, depth=2: 1-hop + 2-hop results merged.
func GraphSearchWithDepth(gs store.GraphStore, query string, topK, depth int) ([]model.SearchResult, error) {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	ss, ok := gs.(store.SearchStore)
	if !ok {
		return nil, fmt.Errorf("graph search requires SearchStore")
	}

	results, err := graphSearchDirect(ss, keywords, topK)
	if err != nil {
		return nil, err
	}

	if depth >= 2 {
		hop2Results, err := graphSearch2Hop(ss, keywords, topK)
		if err == nil {
			results = mergeSearchResults(results, hop2Results)
		}
	}

	return results, nil
}

// graphSearchDirect performs graph search using the SearchStore interface.
// Step 1: Find nodes matching keywords.
// Step 2: Fetch 1-hop edges for matched nodes.
func graphSearchDirect(ss store.SearchStore, keywords []string, topK int) ([]model.SearchResult, error) {
	// Step 1: Find matching nodes
	matchedNodes, err := ss.SearchNodesByKeywords(keywords, topK)
	if err != nil {
		return nil, fmt.Errorf("graph search node query: %w", err)
	}

	if len(matchedNodes) == 0 {
		return nil, nil
	}

	// Build result map keyed by doc_id to deduplicate
	resultMap := make(map[string]*model.SearchResult)

	// Cache node descriptions for human-readable edge labels
	nodeDescCache := make(map[string]string)

	// Add matched nodes as results (also populate cache)
	for _, n := range matchedNodes {
		// Use fulltext BM25 score if available (Neo4j), otherwise fall back to confidence
		score := n.Score
		if score == 0 {
			score = n.Confidence
		}
		r := model.SearchResult{
			DocID:   n.ID,
			Content: fmt.Sprintf("[%s] %s", n.Type, n.Description),
			Score:   score,
			Source:  "graph",
			Metadata: map[string]any{
				"node_id":  n.ID,
				"type":     n.Type,
				"category": n.Category,
				"source":   n.Source,
			},
		}
		resultMap[n.ID] = &r
		if n.Description != "" {
			nodeDescCache[n.ID] = n.Description
		}
	}

	// Step 2: 1-hop edge traversal for each matched node
	for _, n := range matchedNodes {
		edges, err := ss.GetNodeEdges(n.ID, topK)
		if err != nil {
			continue
		}

		for _, edge := range edges {
			// Determine neighbor node
			neighborID := edge.TargetID
			if neighborID == n.ID {
				neighborID = edge.SourceID
			}

			// Resolve labels from cache (lazy fetch if missing)
			resolveLabel := func(id string) string {
				if desc, ok := nodeDescCache[id]; ok && desc != "" {
					return desc
				}
				// Lazy fetch and cache
				desc, _ := ss.GetNodeDescByID(id)
				if desc != "" {
					nodeDescCache[id] = desc
					return desc
				}
				return id
			}

			srcLabel := resolveLabel(edge.SourceID)
			tgtLabel := resolveLabel(edge.TargetID)

			edgeKey := "edge:" + edge.EdgeID
			if _, exists := resultMap[edgeKey]; !exists {
				r := model.SearchResult{
					DocID:   edgeKey,
					Content: fmt.Sprintf("%s —[%s]→ %s | %s", srcLabel, edge.Relation, tgtLabel, edge.Description),
					Score:   edge.Weight,
					Source:  "graph",
					Metadata: map[string]any{
						"edge_id":     edge.EdgeID,
						"source_id":   edge.SourceID,
						"target_id":   edge.TargetID,
						"relation":    edge.Relation,
						"category":    edge.Category,
						"neighbor_id": neighborID,
					},
				}
				resultMap[edgeKey] = &r
			}
		}
	}

	// Convert to sorted slice
	results := make([]model.SearchResult, 0, len(resultMap))
	for _, r := range resultMap {
		results = append(results, *r)
	}

	// Sort by score descending (simple insertion sort for small lists)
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

// graphSearch2Hop finds nodes matching keywords and traverses 2 hops.
// Returns search results with 2-hop path information in metadata.
func graphSearch2Hop(ss store.SearchStore, keywords []string, topK int) ([]model.SearchResult, error) {
	matches, err := ss.SearchNodesByKeywords2Hop(keywords, topK)
	if err != nil {
		return nil, fmt.Errorf("graph search 2-hop query: %w", err)
	}

	var results []model.SearchResult
	for _, m := range matches {
		r := model.SearchResult{
			DocID:   "hop2:" + m.EdgeID,
			Content: fmt.Sprintf("[%s] —[%s]→ [%s] —[%s]→ %s", m.IntermediateID, m.Hop1Relation, m.Relation, m.NodeID, truncate(m.Description, 80)),
			Score:   m.Weight * 0.7, // 2-hop results weighted lower than 1-hop
			Source:  "graph",
			Metadata: map[string]any{
				"node_id":        m.NodeID,
				"type":           m.Type,
				"hop":            2,
				"edge_id":        m.EdgeID,
				"intermediate":   m.IntermediateID,
				"hop1_relation":  m.Hop1Relation,
				"hop2_relation":  m.Relation,
			},
		}
		results = append(results, r)
	}

	return results, nil
}

// mergeSearchResults merges two result slices, deduplicating by DocID.
// Higher score wins on conflict.
func mergeSearchResults(primary, secondary []model.SearchResult) []model.SearchResult {
	seen := make(map[string]bool, len(primary))
	for i := range primary {
		seen[primary[i].DocID] = true
	}
	for _, r := range secondary {
		if !seen[r.DocID] {
			primary = append(primary, r)
			seen[r.DocID] = true
		}
	}
	// Re-sort by score descending
	for i := 1; i < len(primary); i++ {
		for j := i; j > 0 && primary[j].Score > primary[j-1].Score; j-- {
			primary[j], primary[j-1] = primary[j-1], primary[j]
		}
	}
	return primary
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// joinStrings joins strings with separator (helper, kept for compatibility).
func joinStrings(s []string, sep string) string {
	if len(s) == 0 {
		return ""
	}
	result := s[0]
	for i := 1; i < len(s); i++ {
		result += sep + s[i]
	}
	return result
}
