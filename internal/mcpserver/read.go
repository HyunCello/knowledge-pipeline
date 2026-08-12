package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/query"
	"github.com/hyuncello/kg/internal/store"
	mcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/hyuncello/kg/internal/textutil"
)

// registerSearchTool registers the `search` tool: KG²RAG search.
func registerSearchTool(s *server.MCPServer, gs store.GraphStore, vs store.VectorStore, cfg *config.Config) {
	s.AddTool(mcp.NewTool("search",
		mcp.WithDescription("Search the shared knowledge graph for relevant context. Call this at the START of every conversation to find knowledge related to the user's query. Combines graph traversal, vector similarity, and keyword matching (BM25) via RRF fusion. Returns ranked results with source attribution."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Search query text")),
		mcp.WithNumber("top_k", mcp.Description("Maximum number of results to return"), mcp.DefaultNumber(10)),
		mcp.WithString("mode", mcp.Description("Search mode: all|graph|vector|keyword|community"), mcp.DefaultString("all")),
		mcp.WithString("query_type", mcp.Description("Query type hint for optimized search: topic (default, 3-way RRF)|entity (graph 1-hop priority)|conversation (vector priority)|person (graph person priority)|who (use who_knows instead)"), mcp.DefaultString("topic")),
		mcp.WithNumber("depth", mcp.Description("Graph traversal depth (1 or 2)"), mcp.DefaultNumber(1)),
		mcp.WithBoolean("rerank", mcp.Description("Apply LLM-based reranking of merged results"), mcp.DefaultBool(false)),
		mcp.WithString("group_id", mcp.Description("Agent namespace for graph isolation (default: \"default\")"), mcp.DefaultString("default")),
		mcp.WithBoolean("include_historical", mcp.Description("Include historically invalidated edges (default: false = only currently valid)"), mcp.DefaultBool(false)),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q := req.GetString("query", "")
		if q == "" {
			return mcp.NewToolResultError("query is required"), nil
		}
		topK := req.GetInt("top_k", 10)
		mode := req.GetString("mode", "all")
		queryType := req.GetString("query_type", "topic")
		depth := req.GetInt("depth", 1)
		rerank := req.GetBool("rerank", false)
		groupID := req.GetString("group_id", "default")

		// Query type → mode mapping
		switch queryType {
		case "entity":
			mode = "graph"
			depth = 1
		case "conversation":
			mode = "vector"
		case "person":
			mode = "graph"
			depth = 1
		case "who":
			// Redirect to who_knows logic
			mode = "graph"
			depth = 1
			topK = topK * 3
		}
		// include_historical은 현재 temporal 필터가 Neo4j 쿼리에 내장되어 있으므로
		// 향후 확장을 위해 파라미터로만 받는다 (현재는 기본값 false 적용).

		// group_id 일시적 설정 (Neo4j 백엔드만 적용)
		restore := withGroupID(gs, groupID)
		defer restore()

		pipeline := query.NewQueryPipeline(gs, vs, query.PipelineMode(mode))
		pipeline.SetGraphDepth(depth)
		if rerank && cfg.LLM.APIBase != "" {
			pipeline.SetReranker(query.NewReranker(cfg.LLM.APIBase, cfg.LLM.Model, cfg.LLM.APIKey))
		}

		result, err := pipeline.Search(q, topK)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("search failed", err), nil
		}
		return mcp.NewToolResultText(formatSearchResult(q, result)), nil
	})
}

// formatSearchResult renders a *model.QueryResult as human-readable text.
func formatSearchResult(q string, r *model.QueryResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Query: %s\n", q)
	fmt.Fprintf(&b, "Results: %d (graph=%d, vector=%d, keyword=%d, community=%d)\n",
		len(r.SearchResults), r.KGCount, r.VectorCount, r.KeywordCount, r.CommunityCount)
	b.WriteString("---\n")
	for i, sr := range r.SearchResults {
		fmt.Fprintf(&b, "%d. [%s] %.4f %s\n", i+1, sr.Source, sr.Score, textutil.Truncate(sr.Content, 200))
	}
	if r.GraphErr != "" {
		fmt.Fprintf(&b, "graph error: %s\n", r.GraphErr)
	}
	if r.VectorErr != "" {
		fmt.Fprintf(&b, "vector error: %s\n", r.VectorErr)
	}
	if r.KeywordErr != "" {
		fmt.Fprintf(&b, "keyword error: %s\n", r.KeywordErr)
	}
	if r.CommunityErr != "" {
		fmt.Fprintf(&b, "community error: %s\n", r.CommunityErr)
	}
	return b.String()
}

// registerGetNodeTool registers the `get_node` tool: fetch a node by ID.
func registerGetNodeTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("get_node",
		mcp.WithDescription("Retrieve a knowledge graph node by ID (UUID) or description"),
		mcp.WithString("node_id", mcp.Required(), mcp.Description("Node ID (UUID) or description text")),
		mcp.WithString("group_id", mcp.Description("Agent namespace for graph isolation (default: \"default\")"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id := req.GetString("node_id", "")
		if id == "" {
			return mcp.NewToolResultError("node_id is required"), nil
		}
		groupID := req.GetString("group_id", "default")
		restore := withGroupID(gs, groupID)
		defer restore()

		node, err := gs.GetNode(id)
		if err != nil {
			// Fall back to description lookup
			node, err = gs.GetNodeByDescription(id)
			if err != nil {
				return mcp.NewToolResultErrorf("node not found by id or description: %q", id), nil
			}
		}
		return mcp.NewToolResultText(formatNode(node)), nil
	})
}

// formatNode renders a *model.Node as human-readable text.
func formatNode(n *model.Node) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Node: %s\n", n.NodeID)
	fmt.Fprintf(&b, "  Type:        %s\n", n.EntityType)
	fmt.Fprintf(&b, "  Description: %s\n", n.Description)
	fmt.Fprintf(&b, "  Source:      %s\n", n.Source)
	if n.Category != "" {
		fmt.Fprintf(&b, "  Category:    %s\n", n.Category)
	}
	fmt.Fprintf(&b, "  Confidence:  %.2f\n", n.Confidence)
	if n.Rank != "" {
		fmt.Fprintf(&b, "  Rank:        %s\n", n.Rank)
	}
	if n.CreatedBy != "" {
		fmt.Fprintf(&b, "  Created by:  %s\n", n.CreatedBy)
	}
	if n.SourceURI != "" {
		fmt.Fprintf(&b, "  Source URI:  %s\n", n.SourceURI)
	}
	if len(n.Aliases) > 0 {
		fmt.Fprintf(&b, "  Aliases:     %s\n", strings.Join(n.Aliases, ", "))
	}
	return b.String()
}

// registerHopTool registers the `hop` tool: graph traversal (1-hop or 2-hop).
func registerHopTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("hop",
		mcp.WithDescription("Graph traversal from a node (1-hop or 2-hop neighbors)"),
		mcp.WithString("node_id", mcp.Required(), mcp.Description("Starting node ID (UUID) or description")),
		mcp.WithNumber("depth", mcp.Description("Hop depth: 1 or 2"), mcp.DefaultNumber(1)),
		mcp.WithNumber("top_k", mcp.Description("Maximum number of neighbors to return"), mcp.DefaultNumber(10)),
		mcp.WithString("group_id", mcp.Description("Agent namespace for graph isolation (default: \"default\")"), mcp.DefaultString("default")),
		mcp.WithBoolean("include_historical", mcp.Description("Include historically invalidated edges (default: false = only currently valid)"), mcp.DefaultBool(false)),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id := req.GetString("node_id", "")
		if id == "" {
			return mcp.NewToolResultError("node_id is required"), nil
		}
		depth := req.GetInt("depth", 1)
		topK := req.GetInt("top_k", 10)
		groupID := req.GetString("group_id", "default")
		// include_historical은 현재 temporal 필터가 Neo4j 쿼리에 내장되어 있으므로
		// 향후 확장을 위해 파라미터로만 받는다 (현재는 기본값 false 적용).

		restore := withGroupID(gs, groupID)
		defer restore()

		var results []model.HopResult
		var err error
		if depth >= 2 {
			results, err = gs.Search2Hop(id, "", topK)
		} else {
			results, err = gs.Search1Hop(id, "", topK)
		}
		if err != nil {
			return mcp.NewToolResultErrorFromErr("hop failed", err), nil
		}
		return mcp.NewToolResultText(formatHop(id, depth, results)), nil
	})
}

// formatHop renders hop traversal results as human-readable text.
func formatHop(id string, depth int, results []model.HopResult) string {
	var b strings.Builder
	hopLabel := "1-Hop"
	if depth >= 2 {
		hopLabel = "2-Hop"
	}
	fmt.Fprintf(&b, "%s from: %s (%d results)\n", hopLabel, id, len(results))
	for i, r := range results {
		if r.Hop == 2 && r.IntermediateID != "" {
			fmt.Fprintf(&b, "%d. [%s] —[%s]→ [%s] —[%s]→ [%s] %s\n",
				i+1, r.EdgeSourceID, r.Hop1Relation, r.IntermediateID,
				r.Relation, r.EdgeTargetID, textutil.Truncate(r.Description, 100))
		} else {
			fmt.Fprintf(&b, "%d. [%s] %s —[%s]→ [%s] %s\n",
				i+1, r.EdgeSourceID, r.Relation, r.EdgeDesc, r.EdgeTargetID, textutil.Truncate(r.Description, 100))
		}
	}
	return b.String()
}

// registerStatsTool registers the `stats` tool: knowledge graph statistics.
func registerStatsTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("stats",
		mcp.WithDescription("Knowledge graph statistics: node count, edge count, VDB count, source distribution"),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stats, err := gs.Stats()
		if err != nil {
			return mcp.NewToolResultErrorFromErr("stats failed", err), nil
		}
		return mcp.NewToolResultText(formatStats(stats)), nil
	})
}

// formatStats renders *model.GraphStats as human-readable text.
func formatStats(stats *model.GraphStats) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Nodes: %d\n", stats.Nodes)
	fmt.Fprintf(&b, "Edges: %d\n", stats.Edges)
	fmt.Fprintf(&b, "VDB:   %d\n", stats.VDB)
	if stats.SourceDist != nil {
		for kind, dist := range stats.SourceDist {
			fmt.Fprintf(&b, "\n%s sources:\n", kind)
			for src, cnt := range dist {
				fmt.Fprintf(&b, "  %s: %d\n", src, cnt)
			}
		}
	}
	return b.String()
}

// registerGetContextTool registers the `get_context` tool: 검색 + 1-hop 그래프 확장을
// 한 번에 수행하여 대화에 주입할 준비가 된 단일 텍스트 블록을 반환.
// Zep의 get_user_context() 패턴을 참고.
func registerGetContextTool(s *server.MCPServer, gs store.GraphStore, vs store.VectorStore, cfg *config.Config) {
	s.AddTool(mcp.NewTool("get_context",
		mcp.WithDescription("Get pre-assembled context for a conversation. Searches the knowledge graph (graph + vector + keyword), then enriches top results with 1-hop graph traversal. Returns a single text block ready to inject into the conversation context. Call this at the START of a conversation or when the user asks about something you need background knowledge for."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Search query text")),
		mcp.WithNumber("top_k", mcp.Description("Maximum number of search results to return"), mcp.DefaultNumber(5)),
		mcp.WithString("group_id", mcp.Description("Agent namespace for graph isolation (default: \"default\")"), mcp.DefaultString("default")),
		mcp.WithString("format", mcp.Description("Output format: default|compact|json|detailed"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q := req.GetString("query", "")
		if q == "" {
			return mcp.NewToolResultError("query is required"), nil
		}
		topK := req.GetInt("top_k", 5)
		groupID := req.GetString("group_id", "default")
		format := req.GetString("format", "default")

		// group_id 일시적 설정
		restore := withGroupID(gs, groupID)
		defer restore()

		// 1. 3-way 검색 (graph + vector + keyword, RRF merge)
		pipeline := query.NewQueryPipeline(gs, vs, query.ModeAll)
		pipeline.SetGraphDepth(1)
		result, err := pipeline.Search(q, topK)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("get_context search failed", err), nil
		}

		// 2. 상위 3개 노드에 대해 1-hop 엣지 조회
		var hops []hopInfo
		expandLimit := 3
		if expandLimit > len(result.SearchResults) {
			expandLimit = len(result.SearchResults)
		}
		for i := 0; i < expandLimit; i++ {
			sr := result.SearchResults[i]
			if sr.DocID == "" {
				continue
			}
			if _, err := gs.GetNode(sr.DocID); err != nil {
				continue
			}
			hopResults, err := gs.Search1Hop(sr.DocID, "", 5)
			hops = append(hops, hopInfo{nodeID: sr.DocID, hops: hopResults, err: err})
		}

		// 3. 포맷에 따라 결과 조립
		return mcp.NewToolResultText(formatGetContext(q, result, hops, format)), nil
	})
}

// formatGetContext renders the assembled context block in the requested format.
func formatGetContext(q string, r *model.QueryResult, hops []hopInfo, format string) string {
	switch format {
	case "compact":
		return formatGetContextCompact(q, r, hops)
	case "json":
		return formatGetContextJSON(q, r, hops)
	case "detailed":
		return formatGetContextDetailed(q, r, hops)
	default:
		return formatGetContextDefault(q, r, hops)
	}
}

// formatGetContextDefault: ## Knowledge Graph Context + ### Search Results + ### Related Entities
func formatGetContextDefault(q string, r *model.QueryResult, hops []hopInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Knowledge Graph Context\n\n")
	fmt.Fprintf(&b, "Query: %s\n\n", q)

	fmt.Fprintf(&b, "### Search Results\n")
	for i, sr := range r.SearchResults {
		fmt.Fprintf(&b, "%d. [%s] %.4f %s\n", i+1, sr.Source, sr.Score, textutil.Truncate(sr.Content, 200))
	}
	if r.GraphErr != "" {
		fmt.Fprintf(&b, "graph error: %s\n", r.GraphErr)
	}
	if r.VectorErr != "" {
		fmt.Fprintf(&b, "vector error: %s\n", r.VectorErr)
	}
	if r.KeywordErr != "" {
		fmt.Fprintf(&b, "keyword error: %s\n", r.KeywordErr)
	}

	fmt.Fprintf(&b, "\n### Related Entities (1-hop)\n")
	hasHops := false
	for _, h := range hops {
		if h.err != nil || len(h.hops) == 0 {
			continue
		}
		hasHops = true
		for _, hop := range h.hops {
			fmt.Fprintf(&b, "[%s] —[%s]→ [%s] %s\n",
				hop.EdgeSourceID, hop.Relation, hop.EdgeTargetID, textutil.Truncate(hop.Description, 100))
		}
	}
	if !hasHops {
		fmt.Fprintf(&b, "(no 1-hop relations found)\n")
	}
	return b.String()
}

// formatGetContextCompact: 한 줄 요약
func formatGetContextCompact(q string, r *model.QueryResult, hops []hopInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "KG Context: %s\n", q)
	for i, sr := range r.SearchResults {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, sr.Source, textutil.Truncate(sr.Content, 80))
	}
	hasHops := false
	for _, h := range hops {
		if h.err != nil || len(h.hops) == 0 {
			continue
		}
		for _, hop := range h.hops {
			hasHops = true
			fmt.Fprintf(&b, "Related: %s → %s (%s)\n",
				textutil.Truncate(hop.EdgeSourceID, 30), textutil.Truncate(hop.EdgeTargetID, 30), hop.Relation)
		}
	}
	if !hasHops {
		fmt.Fprintf(&b, "Related: (none)\n")
	}
	return b.String()
}

// formatGetContextJSON: JSON 구조
func formatGetContextJSON(q string, r *model.QueryResult, hops []hopInfo) string {
	type resultItem struct {
		Source  string  `json:"source"`
		Score   float64 `json:"score"`
		Type    string  `json:"type,omitempty"`
		Content string  `json:"content"`
	}
	type relatedItem struct {
		Source   string `json:"source"`
		Relation string `json:"relation"`
		Target   string `json:"target"`
	}
	type contextBlock struct {
		Query   string       `json:"query"`
		Results []resultItem `json:"results"`
		Related []relatedItem `json:"related,omitempty"`
	}

	cb := contextBlock{Query: q}
	for _, sr := range r.SearchResults {
		cb.Results = append(cb.Results, resultItem{
			Source:  sr.Source,
			Score:   sr.Score,
			Content: textutil.Truncate(sr.Content, 200),
		})
	}
	for _, h := range hops {
		if h.err != nil || len(h.hops) == 0 {
			continue
		}
		for _, hop := range h.hops {
			cb.Related = append(cb.Related, relatedItem{
				Source:   hop.EdgeSourceID,
				Relation: hop.Relation,
				Target:   hop.EdgeTargetID,
			})
		}
	}
	b, _ := json.Marshal(cb)
	return string(b)
}

// formatGetContextDetailed: 전체 내용, truncate 없음
func formatGetContextDetailed(q string, r *model.QueryResult, hops []hopInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Knowledge Graph Context\n\n")
	fmt.Fprintf(&b, "Query: %s\n", q)
	fmt.Fprintf(&b, "Results: %d (graph=%d, vector=%d, keyword=%d, community=%d)\n\n",
		len(r.SearchResults), r.KGCount, r.VectorCount, r.KeywordCount, r.CommunityCount)

	fmt.Fprintf(&b, "### Search Results\n")
	for i, sr := range r.SearchResults {
		fmt.Fprintf(&b, "%d. [%s] %.4f\n   %s\n", i+1, sr.Source, sr.Score, sr.Content)
	}

	fmt.Fprintf(&b, "\n### Related Entities (1-hop)\n")
	hasHops := false
	for _, h := range hops {
		if h.err != nil || len(h.hops) == 0 {
			continue
		}
		hasHops = true
		for _, hop := range h.hops {
			fmt.Fprintf(&b, "[%s] —[%s]→ [%s]\n   %s\n",
				hop.EdgeSourceID, hop.Relation, hop.EdgeTargetID, hop.Description)
		}
	}
	if !hasHops {
		fmt.Fprintf(&b, "(no 1-hop relations found)\n")
	}
	return b.String()
}

// registerWhoKnowsTool registers the `who_knows` tool: find people who know about a topic.
func registerWhoKnowsTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("who_knows",
		mcp.WithDescription("Find people who are knowledgeable about a given topic. Searches the knowledge graph for entities matching the topic, then finds person nodes connected to those entities. Returns a ranked list of people with their relevance scores and relationship types."),
		mcp.WithString("topic", mcp.Required(), mcp.Description("Topic/entity name to find experts for")),
		mcp.WithNumber("top_k", mcp.Description("Maximum number of people to return"), mcp.DefaultNumber(10)),
		mcp.WithString("group_id", mcp.Description("Agent namespace"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		topic := req.GetString("topic", "")
		if topic == "" {
			return mcp.NewToolResultError("topic is required"), nil
		}
		topK := req.GetInt("top_k", 10)
		groupID := req.GetString("group_id", "default")

		restore := withGroupID(gs, groupID)
		defer restore()

		hops, err := gs.Search1Hop(topic, "", topK*3)
		if err != nil {
			node, err2 := gs.GetNodeByDescription(topic)
			if err2 != nil || node == nil {
				return mcp.NewToolResultError(fmt.Sprintf("no entities found for topic %q", topic)), nil
			}
			hops, err = gs.Search1Hop(node.NodeID, "", topK*3)
			if err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("search failed: %v", err)), nil
			}
		}

		type personInfo struct {
			name      string
			relevance int
			relations map[string]bool
		}
		people := make(map[string]*personInfo)

		for _, hop := range hops {
			if hop.Type == "person" {
				if _, ok := people[hop.NodeID]; !ok {
					people[hop.NodeID] = &personInfo{
						name:      hop.Description,
						relations: make(map[string]bool),
					}
				}
				people[hop.NodeID].relevance++
				people[hop.NodeID].relations[hop.Relation] = true
			}
		}

		type rankedPerson struct {
			name      string
			relevance int
			relations []string
		}
		var ranked []rankedPerson
		for _, p := range people {
			rels := make([]string, 0, len(p.relations))
			for r := range p.relations {
				rels = append(rels, r)
			}
			ranked = append(ranked, rankedPerson{p.name, p.relevance, rels})
		}
		for i := 0; i < len(ranked); i++ {
			for j := i + 1; j < len(ranked); j++ {
				if ranked[j].relevance > ranked[i].relevance {
					ranked[i], ranked[j] = ranked[j], ranked[i]
				}
			}
		}
		if len(ranked) > topK {
			ranked = ranked[:topK]
		}

		var b strings.Builder
		if len(ranked) == 0 {
			fmt.Fprintf(&b, "No people found connected to %q\n", topic)
		} else {
			fmt.Fprintf(&b, "People who know about %q (top %d):\n\n", topic, len(ranked))
			for i, p := range ranked {
				fmt.Fprintf(&b, "%d. %s (relevance: %d", i+1, p.name, p.relevance)
				if len(p.relations) > 0 {
					fmt.Fprintf(&b, ", relations: %s", strings.Join(p.relations, ", "))
				}
				fmt.Fprintf(&b, ")\n")
			}
		}
		return mcp.NewToolResultText(b.String()), nil
	})
}
