package mcpserver

import (
	"fmt"
	"os"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
	"github.com/hyuncello/kg/internal/store/neo4j"
	"github.com/mark3labs/mcp-go/server"
	"github.com/hyuncello/kg/internal/storeinit"
)

// MCPTransport selects how the MCP server listens.
type MCPTransport string

const (
	TransportStdio MCPTransport = "stdio"
	TransportHTTP  MCPTransport = "http"
)

// runMCP loads config, opens stores (Neo4j or DuckDB based on config), registers
// all KG tools on an MCP server, and serves over the chosen transport.
func RunMCP(transport MCPTransport, addr string) error {
	cfg, err := config.Load("")
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	gs, vs, cleanup, err := storeinit.OpenStores(cfg, cfg.DBPath)
	if err != nil {
		return err
	}
	defer cleanup()

	s := NewMCPServer(gs, vs, cfg)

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
func NewMCPServer(gs store.GraphStore, vs store.VectorStore, cfg *config.Config) *server.MCPServer {
	s := server.NewMCPServer("hyuncello-kg", "1.0.0", server.WithToolCapabilities(true))

	registerSearchTool(s, gs, vs, cfg)
	registerGetContextTool(s, gs, vs, cfg) // 신규: 검색 + 1-hop 확장 컨텍스트
	registerGetNodeTool(s, gs)
	registerHopTool(s, gs)
	registerStatsTool(s, gs)
	registerCreateNodeTool(s, gs)      // 신규: 엔티티 생성
	registerCreateEdgeTool(s, gs)      // 신규: 관계 생성
	registerAddObservationTool(s, gs)   // 신규: 관찰 추가

	return s
}

// withGroupID는 MCP 핸들러에서 group_id 파라미터를 받았을 때
// Neo4jGraphStore의 GroupID를 일시적으로 설정하고, 핸들러 종료 후 복원한다.
// MCP 서버는 단일 goroutine에서 처리되므로 스레드 안전하다.
// DuckDB 백엔드인 경우 (Neo4jGraphStore가 아님) 아무 작업도 수행하지 않는다.
// 반환값은 복원 함수로, defer로 호출해야 한다.
func withGroupID(gs store.GraphStore, groupID string) func() {
	if groupID == "" {
		return func() {}
	}
	if ngs, ok := gs.(*neo4j.GraphStore); ok {
		orig := ngs.GroupID
		ngs.GroupID = groupID
		return func() { ngs.GroupID = orig }
	}
	return func() {}
}

// hopInfo holds 1-hop traversal results for a single node, used by get_context.
type hopInfo struct {
	nodeID string
	hops   []model.HopResult
	err    error
}
