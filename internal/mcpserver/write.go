package mcpserver

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
	mcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerCreateNodeTool registers the `create_node` tool: 새 엔티티 노드 생성.
func registerCreateNodeTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("create_node",
		mcp.WithDescription("Create a new entity node in the knowledge graph. Use when you discover a new entity during conversation that should be persisted for future reference."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Entity name / description")),
		mcp.WithString("type", mcp.Description("Entity type (e.g. person, concept, artifact, project)"), mcp.DefaultString("concept")),
		mcp.WithString("source", mcp.Description("Source of the node (e.g. mcp, hermes, user)"), mcp.DefaultString("mcp")),
		mcp.WithString("group_id", mcp.Description("Agent namespace (default: \"default\")"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		name := req.GetString("name", "")
		if name == "" {
			return mcp.NewToolResultError("name is required"), nil
		}
		entityType := req.GetString("type", "concept")
		source := req.GetString("source", "mcp")
		groupID := req.GetString("group_id", "default")

		node := &model.Node{
			NodeID:      uuid.New().String(),
			Name:        name,
			Description: name,
			EntityType:  entityType,
			Source:      source,
			Confidence:  1.0,
			GroupID:     groupID,
		}
		created, err := gs.UpsertNode(node)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("create_node failed", err), nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Created node:\n")
		fmt.Fprintf(&b, "  ID:          %s\n", node.NodeID)
		fmt.Fprintf(&b, "  Description: %s\n", node.Description)
		fmt.Fprintf(&b, "  Type:        %s\n", node.EntityType)
		fmt.Fprintf(&b, "  Source:      %s\n", node.Source)
		fmt.Fprintf(&b, "  Created:     %v\n", created)
		return mcp.NewToolResultText(b.String()), nil
	})
}

// registerCreateEdgeTool registers the `create_edge` tool: 두 노드 간 관계 생성.
func registerCreateEdgeTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("create_edge",
		mcp.WithDescription("Create a relationship (edge) between two existing nodes in the knowledge graph. Use when you discover a relationship between entities during conversation."),
		mcp.WithString("source_name", mcp.Required(), mcp.Description("Source node name (description)")),
		mcp.WithString("target_name", mcp.Required(), mcp.Description("Target node name (description)")),
		mcp.WithString("relation", mcp.Required(), mcp.Description("Relationship type (e.g. uses, developed_by, related_to)")),
		mcp.WithString("description", mcp.Description("Optional edge description / context")),
		mcp.WithString("source", mcp.Description("Source of the edge (e.g. mcp, hermes, user)"), mcp.DefaultString("mcp")),
		mcp.WithString("group_id", mcp.Description("Agent namespace (default: \"default\")"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sourceName := req.GetString("source_name", "")
		targetName := req.GetString("target_name", "")
		relation := req.GetString("relation", "")
		description := req.GetString("description", "")
		source := req.GetString("source", "mcp")
		groupID := req.GetString("group_id", "default")

		if sourceName == "" || targetName == "" || relation == "" {
			return mcp.NewToolResultError("source_name, target_name, and relation are required"), nil
		}

		// group_id 일시적 설정
		restore := withGroupID(gs, groupID)
		defer restore()

		// 1. source 노드 조회
		sourceNode, err := gs.GetNodeByDescription(sourceName)
		if err != nil {
			return mcp.NewToolResultErrorf("source node not found: %q (%v)", sourceName, err), nil
		}
		// 2. target 노드 조회
		targetNode, err := gs.GetNodeByDescription(targetName)
		if err != nil {
			return mcp.NewToolResultErrorf("target node not found: %q (%v)", targetName, err), nil
		}

		// 3. 엣지 생성
		edge := &model.Edge{
			SourceID:    sourceNode.NodeID,
			TargetID:    targetNode.NodeID,
			Relation:    relation,
			Description: description,
			Source:      source,
			Confidence:  1.0,
		}
		created, err := gs.UpsertEdge(edge)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("create_edge failed", err), nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Created edge:\n")
		fmt.Fprintf(&b, "  Source:    %s (%s)\n", sourceNode.Description, sourceNode.NodeID)
		fmt.Fprintf(&b, "  Relation:  %s\n", edge.Relation)
		fmt.Fprintf(&b, "  Target:    %s (%s)\n", targetNode.Description, targetNode.NodeID)
		if edge.Description != "" {
			fmt.Fprintf(&b, "  Desc:      %s\n", edge.Description)
		}
		fmt.Fprintf(&b, "  Source:    %s\n", edge.Source)
		fmt.Fprintf(&b, "  Created:   %v\n", created)
		return mcp.NewToolResultText(b.String()), nil
	})
}

// registerAddObservationTool registers the `add_observation` tool: 기존 노드에 관찰 추가.
func registerAddObservationTool(s *server.MCPServer, gs store.GraphStore) {
	s.AddTool(mcp.NewTool("add_observation",
		mcp.WithDescription("Add an observation (alias or additional context) to an existing node. Use when you want to enrich an entity with new information discovered during conversation."),
		mcp.WithString("node_name", mcp.Required(), mcp.Description("Node name (description) to enrich")),
		mcp.WithString("observation", mcp.Required(), mcp.Description("Observation text to append")),
		mcp.WithString("group_id", mcp.Description("Agent namespace (default: \"default\")"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		nodeName := req.GetString("node_name", "")
		observation := req.GetString("observation", "")
		groupID := req.GetString("group_id", "default")
		if nodeName == "" || observation == "" {
			return mcp.NewToolResultError("node_name and observation are required"), nil
		}

		// group_id 일시적 설정
		restore := withGroupID(gs, groupID)
		defer restore()

		// 1. 노드 조회
		node, err := gs.GetNodeByDescription(nodeName)
		if err != nil {
			return mcp.NewToolResultErrorf("node not found: %q (%v)", nodeName, err), nil
		}

		// 2. Description에 observation을 append (또는 aliases에 추가)
		// Description이 비어있으면 observation으로 설정, 아니면 개행으로 append
		if node.Description == "" {
			node.Description = observation
		} else {
			node.Description = node.Description + "\n" + observation
		}

		// 3. 업데이트
		_, err = gs.UpsertNode(node)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("add_observation failed", err), nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Updated node:\n")
		fmt.Fprintf(&b, "  ID:          %s\n", node.NodeID)
		fmt.Fprintf(&b, "  Description: %s\n", node.Description)
		fmt.Fprintf(&b, "  Type:        %s\n", node.EntityType)
		fmt.Fprintf(&b, "  Source:      %s\n", node.Source)
		return mcp.NewToolResultText(b.String()), nil
	})
}

// registerCreateChunkTool registers the `create_chunk` tool: 대화를 VDB chunk로 저장.
// 외부 에이전트의 sync-turn 훅이 호출. status=pending으로 저장되고,
// 서버측 가치 판정 goroutine이 queued/skipped로 분류한 후
// 배치 NER 파이프라인이 구조화된 노드/엣지로 추출.
func registerCreateChunkTool(s *server.MCPServer, vs store.VectorStore) {
	s.AddTool(mcp.NewTool("create_chunk",
		mcp.WithDescription("Store a conversation turn as a raw chunk in the vector database. "+
			"Used by external agent sync hooks to persist conversations for later entity extraction. "+
			"Chunks are immediately searchable via vector search, and queued for batch NER extraction."),
		mcp.WithString("content", mcp.Required(), mcp.Description("Conversation text to store")),
		mcp.WithString("source", mcp.Description("Source agent (e.g. claude-code, codex, opencode)"), mcp.DefaultString("mcp")),
		mcp.WithString("source_uri", mcp.Description("Optional source URI (e.g. agent session ID)")),
		mcp.WithString("group_id", mcp.Description("Agent namespace"), mcp.DefaultString("default")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		content := req.GetString("content", "")
		if content == "" {
			return mcp.NewToolResultError("content is required"), nil
		}
		source := req.GetString("source", "mcp")
		sourceURI := req.GetString("source_uri", "")
		groupID := req.GetString("group_id", "default")

		chunk := &model.Chunk{
			ChunkID:   uuid.New().String(),
			Source:    source,
			SourceURI: sourceURI,
			Content:   content,
			DocID:     groupID,
			CreatedAt: time.Now().Unix(),
		}

		// UpsertWithHash handles embedding internally
		embedded, err := vs.UpsertWithHash(chunk)
		if err != nil {
			return mcp.NewToolResultErrorFromErr("create_chunk failed", err), nil
		}

		// Set status=pending for the 3-tier pipeline
		if err := vs.SetChunkStatus(chunk.ChunkID, "pending"); err != nil {
			// Non-fatal: chunk is stored, just won't be picked up by pipeline
			fmt.Fprintf(os.Stderr, "warning: SetChunkStatus failed: %v\n", err)
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Stored chunk:\n")
		fmt.Fprintf(&b, "  ID:       %s\n", chunk.ChunkID)
		fmt.Fprintf(&b, "  Source:   %s\n", source)
		fmt.Fprintf(&b, "  GroupID:  %s\n", groupID)
		fmt.Fprintf(&b, "  Embedded: %v\n", embedded)
		fmt.Fprintf(&b, "  Status:   pending\n")
		fmt.Fprintf(&b, "  Length:   %d chars\n", len(content))
		return mcp.NewToolResultText(b.String()), nil
	})
}
