package query

import (
	"fmt"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// epistemicLabelFromSource maps a source provenance to an epistemic label.
// Used to populate search result metadata with epistemic classification.
//
// Mapping (Hindsight 4-network, arxiv 2512.12818 §3.1):
//   - slack, linear, hermes → "fact" (extracted from source)
//   - llm, ner → "inference" (LLM-inferred)
//   - "" → "" (unknown)
func epistemicLabelFromSource(source string) string {
	switch source {
	case "slack", "linear", "hermes", "notion", "rss", "slack_image":
		return "fact"
	case "llm", "ner":
		return "inference"
	default:
		return ""
	}
}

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
		// Determine epistemic label from source provenance
		epistemic := epistemicLabelFromSource(n.Source)
		r := model.SearchResult{
			DocID:   n.ID,
			Content: fmt.Sprintf("[%s] %s", n.Type, n.Description),
			Score:   score,
			Source:  "graph",
			Metadata: map[string]any{
				"node_id":   n.ID,
				"type":      n.Type,
				"category":  n.Category,
				"source":    n.Source,
				"epistemic": epistemic,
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

			// Trust-aware scoring: combine weight with confidence and provenance.
			// - slack_ingest (extracted): trust boost +0.3
			// - llm (inferred): trust based on confidence
			// - hermes: trust boost +0.2
			trustScore := edge.Weight
			if trustScore == 0 {
				trustScore = 0.5 // default neutral
			}
			switch edge.CreatedBy {
			case "slack_ingest":
				trustScore += 0.3 // extracted from source — high trust
			case "hermes":
				trustScore += 0.2
			case "llm":
				// inferred — scale by confidence
				if edge.Confidence > 0 {
					trustScore *= edge.Confidence
				}
			}
			// Clamp to [0, 1.5]
			if trustScore > 1.5 {
				trustScore = 1.5
			}

			edgeKey := "edge:" + edge.EdgeID
			if _, exists := resultMap[edgeKey]; !exists {
				r := model.SearchResult{
					DocID:   edgeKey,
					Content: fmt.Sprintf("%s —[%s]→ %s | %s", srcLabel, edge.Relation, tgtLabel, edge.Description),
					Score:   trustScore,
					Source:  "graph",
					Metadata: map[string]any{
						"edge_id":     edge.EdgeID,
						"source_id":   edge.SourceID,
						"target_id":   edge.TargetID,
						"relation":    edge.Relation,
						"category":    edge.Category,
						"neighbor_id": neighborID,
						"confidence":  edge.Confidence,
						"created_by":  edge.CreatedBy,
						"trust":       edge.CreatedBy == "slack_ingest" || edge.CreatedBy == "hermes",
					},
				}
				resultMap[edgeKey] = &r
			}
		}
	}

	// Convert to sorted slice — nodes and edges separately
	// Nodes get fulltext BM25 scores (typically 4-6), edges get trust scores (0-1.5).
	// If we sort them together, nodes always dominate and edges get cut off.
	// Solution: return topK nodes AND topK edges, interleaved by score ratio.
	nodeResults := make([]model.SearchResult, 0)
	edgeResults := make([]model.SearchResult, 0)
	for _, r := range resultMap {
		if len(r.DocID) >= 5 && r.DocID[:5] == "edge:" {
			edgeResults = append(edgeResults, *r)
		} else {
			nodeResults = append(nodeResults, *r)
		}
	}

	// Sort each by score descending
	sortByScore(nodeResults)
	sortByScore(edgeResults)

	// Trim each to topK (but reserve half for edges so both appear)
	halfK := topK
	if topK >= 4 {
		halfK = topK / 2
	}
	if len(nodeResults) > halfK {
		nodeResults = nodeResults[:halfK]
	}
	if len(edgeResults) > halfK {
		edgeResults = edgeResults[:halfK]
	}

	// Normalize scores: node BM25 scores (4-6) and edge trust scores (0-1.5)
	// are in completely different ranges. Normalize each to 0-1 so they're
	// comparable and topK truncation includes both.
	if len(nodeResults) > 1 {
		minN := nodeResults[len(nodeResults)-1].Score
		maxN := nodeResults[0].Score
		rangeN := maxN - minN
		if rangeN < 0.001 {
			rangeN = 0.001
		}
		for i := range nodeResults {
			nodeResults[i].Score = (nodeResults[i].Score - minN) / rangeN
		}
	} else if len(nodeResults) == 1 {
		nodeResults[0].Score = 1.0
	}
	if len(edgeResults) > 1 {
		minE := edgeResults[len(edgeResults)-1].Score
		maxE := edgeResults[0].Score
		rangeE := maxE - minE
		if rangeE < 0.001 {
			rangeE = 0.001
		}
		for i := range edgeResults {
			edgeResults[i].Score = (edgeResults[i].Score - minE) / rangeE
		}
	} else if len(edgeResults) == 1 {
		edgeResults[0].Score = 1.0
	}

	// Merge: nodes and edges, sorted by normalized score.
	// Give nodes a slight boost (×1.0) vs edges (×0.9) so nodes rank
	// slightly higher when scores are equal — nodes are the primary match.
	for i := range edgeResults {
		edgeResults[i].Score *= 0.9
	}
	results := append(nodeResults, edgeResults...)
	sortByScore(results)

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

// sortByScore sorts search results by score descending (insertion sort).
func sortByScore(results []model.SearchResult) {
	for i := 1; i < len(results); i++ {
		for j := i; j > 0 && results[j].Score > results[j-1].Score; j-- {
			results[j], results[j-1] = results[j-1], results[j]
		}
	}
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
