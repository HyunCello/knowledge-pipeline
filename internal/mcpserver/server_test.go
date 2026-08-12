package mcpserver

// Phase 7 TDD: MCP 도구 등록 검증
// - newMCPServer가 8개 도구(search, get_context, get_node, hop, stats,
//   create_node, create_edge, add_observation)를 모두 등록하는지 확인.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/model"
	"github.com/mark3labs/mcp-go/server"
)

// --- Mock stores for MCP tool registration tests ---

type mcpMockGraphStore struct {
	nodes map[string]*model.Node
	edges []*model.Edge
}

func newMCPMockGraphStore() *mcpMockGraphStore {
	return &mcpMockGraphStore{nodes: make(map[string]*model.Node)}
}

func (m *mcpMockGraphStore) GetNode(id string) (*model.Node, error) {
	if n, ok := m.nodes[id]; ok {
		return n, nil
	}
	return nil, fmt.Errorf("not found")
}

func (m *mcpMockGraphStore) GetNodeByDescription(desc string) (*model.Node, error) {
	for _, n := range m.nodes {
		if n.Description == desc {
			return n, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func (m *mcpMockGraphStore) UpsertNode(n *model.Node) (bool, error) {
	m.nodes[n.NodeID] = n
	return true, nil
}

func (m *mcpMockGraphStore) UpsertEdge(e *model.Edge) (bool, error) {
	m.edges = append(m.edges, e)
	return true, nil
}

func (m *mcpMockGraphStore) InsertNode(n *model.Node) error { return nil }
func (m *mcpMockGraphStore) InsertEdge(e *model.Edge) error { return nil }
func (m *mcpMockGraphStore) BulkInsertNodes(nodes []model.Node) (int, error) {
	for i := range nodes {
		m.nodes[nodes[i].NodeID] = &nodes[i]
	}
	return len(nodes), nil
}
func (m *mcpMockGraphStore) BulkInsertEdges(edges []model.Edge) (int, error) {
	m.edges = append(m.edges, &edges[0])
	return len(edges), nil
}
func (m *mcpMockGraphStore) BulkUpsertNodes(nodes []model.Node) (int, error) {
	for i := range nodes {
		m.nodes[nodes[i].NodeID] = &nodes[i]
	}
	return len(nodes), nil
}
func (m *mcpMockGraphStore) BulkUpsertEdges(edges []model.Edge) (int, error) {
	m.edges = append(m.edges, &edges[0])
	return len(edges), nil
}
func (m *mcpMockGraphStore) Search1Hop(nodeID string, relation string, limit int) ([]model.HopResult, error) {
	return nil, nil
}
func (m *mcpMockGraphStore) Search2Hop(nodeID string, relation string, limit int) ([]model.HopResult, error) {
	return nil, nil
}
func (m *mcpMockGraphStore) Stats() (*model.GraphStats, error) {
	return &model.GraphStats{Nodes: len(m.nodes), Edges: len(m.edges)}, nil
}
func (m *mcpMockGraphStore) GetWatermark(source, resourceID string) (string, error) {
	return "", nil
}
func (m *mcpMockGraphStore) SetWatermark(source, resourceID, watermark string) error {
	return nil
}
func (m *mcpMockGraphStore) Close() error { return nil }
func (m *mcpMockGraphStore) DeleteNode(nodeID string) error { return nil }

type mcpMockVectorStore struct{}

func (m *mcpMockVectorStore) Search(query string, topK int) ([]model.SearchResult, error) {
	return nil, nil
}
func (m *mcpMockVectorStore) SearchByEmbedding(emb []float32, topK int) ([]model.SearchResult, error) {
	return nil, nil
}
func (m *mcpMockVectorStore) Upsert(chunk *model.Chunk) error { return nil }
func (m *mcpMockVectorStore) Embed(texts []string) ([][]float32, error) {
	return nil, nil
}
func (m *mcpMockVectorStore) EmbedQuery(text string) ([]float32, error) {
	return nil, nil
}
func (m *mcpMockVectorStore) UpsertWithHash(chunk *model.Chunk) (bool, error) {
	return true, nil
}
func (m *mcpMockVectorStore) HasMatchingHash(chunkID, hash string) bool {
	return false
}
func (m *mcpMockVectorStore) MarkSeen(chunkIDs []string, token string) error {
	return nil
}
func (m *mcpMockVectorStore) SweepUnseen(source, token string) (int, error) {
	return 0, nil
}
func (m *mcpMockVectorStore) Close() error { return nil }

func (m *mcpMockVectorStore) SetChunkStatus(chunkID, status string) error { return nil }
func (m *mcpMockVectorStore) GetChunksByStatus(status string, limit int) ([]string, error) {
	return nil, nil
}
func (m *mcpMockVectorStore) GetChunkContent(chunkID string) (string, error) {
	return "", nil
}

// --- Tests ---

// TestNewMCPServerRegistersAllTools는 newMCPServer가 nil이 아니고
// 8개 도구를 모두 등록하는지 검증한다.
func TestNewMCPServerRegistersAllTools(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	if s == nil {
		t.Fatal("newMCPServer returned nil")
	}

	tools := s.ListTools()
	if tools == nil {
		t.Fatal("ListTools returned nil — no tools registered")
	}

	wantTools := []string{
		"search",
		"get_context",
		"get_node",
		"hop",
		"stats",
		"create_node",
		"create_edge",
		"add_observation",
	}

	for _, name := range wantTools {
		if _, ok := tools[name]; !ok {
			t.Errorf("tool %q not registered in newMCPServer", name)
		}
	}
	if t.Failed() {
		t.Logf("registered tools: %v", toolNames(tools))
	}
}

// TestSearchToolDescriptionOptimized는 search 도구의 설명이
// 최적화된 버전으로 변경되었는지 확인한다.
func TestSearchToolDescriptionOptimized(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	tools := s.ListTools()

	tool, ok := tools["search"]
	if !ok {
		t.Fatal("search tool not found")
	}

	desc := tool.Tool.Description
	// 최적화된 설명에 "START of every conversation" 문구가 포함되어야 함
	if !strings.Contains(desc, "START of every conversation") {
		t.Errorf("search tool description not optimized: %q", desc)
	}
	// 구버전 설명이 아닌지 확인
	if strings.Contains(desc, "KG²RAG search over the knowledge graph") {
		t.Errorf("search tool description still uses old text: %q", desc)
	}
}

// TestGetContextToolRegistered는 get_context 도구가 올바른 설명과 함께 등록되었는지 확인한다.
func TestGetContextToolRegistered(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	tools := s.ListTools()

	tool, ok := tools["get_context"]
	if !ok {
		t.Fatal("get_context tool not found")
	}
	if !strings.Contains(tool.Tool.Description, "pre-assembled context") {
		t.Errorf("get_context description unexpected: %q", tool.Tool.Description)
	}
}

// TestCreateNodeToolRegistered는 create_node 도구가 등록되었는지 확인한다.
func TestCreateNodeToolRegistered(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	tools := s.ListTools()

	tool, ok := tools["create_node"]
	if !ok {
		t.Fatal("create_node tool not found")
	}
	if !strings.Contains(tool.Tool.Description, "new entity node") {
		t.Errorf("create_node description unexpected: %q", tool.Tool.Description)
	}
}

// TestCreateEdgeToolRegistered는 create_edge 도구가 등록되었는지 확인한다.
func TestCreateEdgeToolRegistered(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	tools := s.ListTools()

	tool, ok := tools["create_edge"]
	if !ok {
		t.Fatal("create_edge tool not found")
	}
	if !strings.Contains(tool.Tool.Description, "relationship (edge)") {
		t.Errorf("create_edge description unexpected: %q", tool.Tool.Description)
	}
}

// TestAddObservationToolRegistered는 add_observation 도구가 등록되었는지 확인한다.
func TestAddObservationToolRegistered(t *testing.T) {
	gs := newMCPMockGraphStore()
	vs := &mcpMockVectorStore{}
	cfg := &config.Config{}

	s := NewMCPServer(gs, vs, cfg)
	tools := s.ListTools()

	tool, ok := tools["add_observation"]
	if !ok {
		t.Fatal("add_observation tool not found")
	}
	if !strings.Contains(tool.Tool.Description, "observation") {
		t.Errorf("add_observation description unexpected: %q", tool.Tool.Description)
	}
}

// toolNames returns the sorted list of tool names for logging.
func toolNames(tools map[string]*server.ServerTool) []string {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	return names
}
