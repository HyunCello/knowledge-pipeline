package mcpserver

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
	"github.com/hyuncello/kg/internal/store/neo4j"
	"github.com/hyuncello/kg/internal/storeinit"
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
func RunMCP(transport MCPTransport, addr string, authToken string) error {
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

	// Start background chunk evaluator (3-tier pipeline Tier 2)
	// Only for HTTP transport — stdio is short-lived
	if transport == TransportHTTP {
		evaluator := NewChunkEvaluator(vs)
		evaluator.Start()
	}

	switch transport {
	case TransportHTTP:
		httpServer := server.NewStreamableHTTPServer(s)
		if authToken != "" {
			// Wrap the MCP handler with Bearer token auth.
			// StreamableHTTPServer implements http.Handler, so we wrap it
			// and serve via our own http.Server instead of mcp-go's Start().
			wrapped := authMiddleware(authToken, httpServer)
			mux := http.NewServeMux()
			mux.Handle("/mcp", wrapped)
			srv := &http.Server{Addr: addr, Handler: mux}
			fmt.Fprintf(os.Stderr, "MCP server listening on http://%s/mcp\n", addr)
			fmt.Fprintf(os.Stderr, "Auth: bearer token enabled (local requests bypass)\n")
			return srv.ListenAndServe()
		}
		fmt.Fprintf(os.Stderr, "MCP server listening on http://%s/mcp\n", addr)
		return httpServer.Start(addr)
	default:
		return server.ServeStdio(s)
	}
}

// authMiddleware returns an http.Handler that wraps the MCP server's own
// ServeHTTP with Bearer token authentication.  Requests from localhost
// (127.0.0.1, ::1) bypass auth — Hermes in-process and local CLI tools work
// without a token.  Remote requests must include "Authorization: Bearer <token>".
//
// We can't use WithStreamableHTTPServer because mcp-go's Start() doesn't
// re-register itself as the handler when a custom http.Server is provided.
// Instead we wrap the StreamableHTTPServer (which implements http.Handler)
// with our auth check and register the wrapper on a fresh mux.
func authMiddleware(token string, next http.Handler) http.Handler {
	secret := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLocalhost(r) {
			next.ServeHTTP(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if auth == "" {
			writeUnauthorized(w, "missing Authorization header")
			return
		}
		parts := strings.SplitN(auth, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeUnauthorized(w, "invalid Authorization format")
			return
		}
		if subtle.ConstantTimeCompare([]byte(parts[1]), secret) != 1 {
			writeUnauthorized(w, "invalid token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprintf(w, `{"jsonrpc":"2.0","id":null,"error":{"code":-32001,"message":"unauthorized: %s"}}`, msg)
}

// isLocalhost returns true for requests that originate from the local machine.
// Direct local connections (127.0.0.1, ::1) without a proxy header bypass auth.
// Requests arriving through Cloudflare Tunnel carry CF-Connecting-IP and are
// treated as remote even though the TCP connection comes from 127.0.0.1.
func isLocalhost(r *http.Request) bool {
	// If a proxy forwarded this request, treat as remote.
	// Cloudflare Tunnel always sets CF-Connecting-IP to the real client IP.
	if r.Header.Get("CF-Connecting-IP") != "" {
		return false
	}
	if r.Header.Get("X-Forwarded-For") != "" {
		return false
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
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
	registerWhoKnowsTool(s, gs)       // 신규: 전문가 매핑
	registerCreateNodeTool(s, gs)      // 신규: 엔티티 생성
	registerCreateEdgeTool(s, gs)      // 신규: 관계 생성
	registerAddObservationTool(s, gs)  // 신규: 관찰 추가
	registerCreateChunkTool(s, vs)     // 신규: 대화 chunk 저장 (3-tier pipeline)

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
