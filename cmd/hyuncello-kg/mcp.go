package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/query"
	"github.com/hyuncello/kg/internal/store"
	mcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// MCPTransport selects how the MCP server listens.
type MCPTransport string

const (
	TransportStdio MCPTransport = "stdio"
	TransportHTTP  MCPTransport = "http"
)

// runMCP loads config, opens stores (Neo4j or DuckDB based on config), registers
// all KG tools on an MCP server, and serves over the chosen transport.
func runMCP(transport MCPTransport, addr string) error {
	cfg, err := config.Load("")
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	gs, vs, cleanup, err := openStores(cfg, cfg.DBPath)
	if err != nil {
		return err
	}
	defer cleanup()

	s := newMCPServer(gs, vs, cfg)

	switch transport {
	case TransportHTTP:
		httpServer := server.NewStreamableHTTPServer(s)
		fmt.Fprintf(os.Stderr, "MCP server listening on http://%s/mcp\n", addr)
		return httpServer.Start(addr)
	default:
		return server.ServeStdio(s)
	}
}

// newMCPServer builds an *server.MCPServer with all hyuncello-kg tools registered.
// Exposed separately from runMCP so it can be unit-tested without binding stdio.
func newMCPServer(gs store.GraphStore, vs store.VectorStore, cfg *config.Config) *server.MCPServer {
	s := server.NewMCPServer("hyuncello-kg", "1.0.0", server.WithToolCapabilities(true))

	registerSearchTool(s, gs, vs, cfg)
	registerGetNodeTool(s, gs)
	registerHopTool(s, gs)
	registerStatsTool(s, gs)

	return s
}

// registerSearchTool registers the `search` tool: KG²RAG search.
func registerSearchTool(s *server.MCPServer, gs store.GraphStore, vs store.VectorStore, cfg *config.Config) {
	s.AddTool(mcp.NewTool("search",
		mcp.WithDescription("KG²RAG search over the knowledge graph (graph + vector + keyword, merged via RRF)"),
		mcp.WithString("query", mcp.Required(), mcp.Description("Search query text")),
		mcp.WithNumber("top_k", mcp.Description("Maximum number of results to return"), mcp.DefaultNumber(10)),
		mcp.WithString("mode", mcp.Description("Search mode: all|graph|vector|keyword|community"), mcp.DefaultString("all")),
		mcp.WithNumber("depth", mcp.Description("Graph traversal depth (1 or 2)"), mcp.DefaultNumber(1)),
		mcp.WithBoolean("rerank", mcp.Description("Apply LLM-based reranking of merged results"), mcp.DefaultBool(false)),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q := req.GetString("query", "")
		if q == "" {
			return mcp.NewToolResultError("query is required"), nil
		}
		topK := req.GetInt("top_k", 10)
		mode := req.GetString("mode", "all")
		depth := req.GetInt("depth", 1)
		rerank := req.GetBool("rerank", false)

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
		fmt.Fprintf(&b, "%d. [%s] %.4f %s\n", i+1, sr.Source, sr.Score, truncate(sr.Content, 200))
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
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id := req.GetString("node_id", "")
		if id == "" {
			return mcp.NewToolResultError("node_id is required"), nil
		}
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
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id := req.GetString("node_id", "")
		if id == "" {
			return mcp.NewToolResultError("node_id is required"), nil
		}
		depth := req.GetInt("depth", 1)
		topK := req.GetInt("top_k", 10)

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
				r.Relation, r.EdgeTargetID, truncate(r.Description, 100))
		} else {
			fmt.Fprintf(&b, "%d. [%s] %s —[%s]→ [%s] %s\n",
				i+1, r.EdgeSourceID, r.Relation, r.EdgeDesc, r.EdgeTargetID, truncate(r.Description, 100))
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
