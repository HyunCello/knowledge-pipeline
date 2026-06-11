package ingest

import (
	"encoding/json"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func TestMapIssueToNode(t *testing.T) {
	issue := LinearIssue{
		ID:          "issue-123",
		Title:       "Fix login bug",
		Description: "Users cannot log in",
		State:       LinearState{ID: "state-1", Name: "In Progress", Type: "started"},
		Assignee:    &LinearUser{ID: "user-1", Name: "alice", Email: "alice@test.com", DisplayName: "Alice"},
		Labels:      LinearLabels{Nodes: []LinearLabel{{ID: "label-1", Name: "bug"}}},
		Priority:    2,
		CreatedAt:   "2024-01-15T10:00:00Z",
		URL:         "https://linear.app/issue/123",
	}

	node := MapIssueToNode(issue)

	if node.EntityType != "issue" {
		t.Errorf("expected type 'issue', got %q", node.EntityType)
	}
	if node.Source != "linear" {
		t.Errorf("expected source 'linear', got %q", node.Source)
	}
	if node.Confidence != 0.90 {
		t.Errorf("expected confidence 0.90, got %f", node.Confidence)
	}
	if node.SourceURI != "https://linear.app/issue/123" {
		t.Errorf("expected source_uri 'https://linear.app/issue/123', got %q", node.SourceURI)
	}
	if node.CreatedBy != "linear_ingest" {
		t.Errorf("expected created_by 'linear_ingest', got %q", node.CreatedBy)
	}
	if node.ValidFrom != "2024-01-15T10:00:00Z" {
		t.Errorf("expected valid_from '2024-01-15T10:00:00Z', got %q", node.ValidFrom)
	}
	if node.Rank != "normal" {
		t.Errorf("expected rank normal, got %s", node.Rank)
	}

	// Verify description includes title
	if len(node.Description) == 0 {
		t.Error("expected non-empty description")
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["linearId"] != "issue-123" {
		t.Errorf("expected provenance linearId 'issue-123', got %v", prov["linearId"])
	}

	// Verify deterministic ID
	node2 := MapIssueToNode(issue)
	if node.NodeID != node2.NodeID {
		t.Errorf("node IDs are not deterministic: %s != %s", node.NodeID, node2.NodeID)
	}
}

func TestMapProjectToNode(t *testing.T) {
	project := LinearProject{
		ID:          "proj-1",
		Name:        "Project Alpha",
		Description: "Alpha project",
		State:       "active",
		Lead:        &LinearProjectLead{ID: "user-1", Name: "alice", DisplayName: "Alice"},
		StartDate:   "2024-01-01",
		TargetDate:  "2024-06-30",
		URL:         "https://linear.app/project/1",
	}

	node := MapProjectToNode(project)

	if node.EntityType != "project" {
		t.Errorf("expected type 'project', got %q", node.EntityType)
	}
	if node.Source != "linear" {
		t.Errorf("expected source 'linear', got %q", node.Source)
	}
	if node.Confidence != 0.90 {
		t.Errorf("expected confidence 0.90, got %f", node.Confidence)
	}
}

func TestMapUserToNode(t *testing.T) {
	user := LinearUser{
		ID:          "user-1",
		Name:        "alice",
		Email:       "alice@test.com",
		DisplayName: "Alice Smith",
	}

	node := MapUserToNode(user)

	if node.EntityType != "person" {
		t.Errorf("expected type 'person', got %q", node.EntityType)
	}
	if node.Description != "Alice Smith" {
		t.Errorf("expected description 'Alice Smith', got %q", node.Description)
	}
	if len(node.Aliases) != 2 || node.Aliases[0] != "alice" || node.Aliases[1] != "alice@test.com" {
		t.Errorf("expected aliases [alice, alice@test.com], got %v", node.Aliases)
	}
}

func TestMapLabelToNode(t *testing.T) {
	label := LinearLabel{ID: "label-1", Name: "bug"}

	node := MapLabelToNode(label)

	if node.EntityType != "label" {
		t.Errorf("expected type 'label', got %q", node.EntityType)
	}
	if node.Description != "bug" {
		t.Errorf("expected description 'bug', got %q", node.Description)
	}
}

func TestMapTeamToNode(t *testing.T) {
	team := LinearTeam{
		ID:          "team-1",
		Name:        "SW2",
		Key:         "SW2",
		Description: "SW2 Team",
	}

	node := MapTeamToNode(team)

	if node.EntityType != "team" {
		t.Errorf("expected type 'team', got %q", node.EntityType)
	}
	if len(node.Aliases) != 1 || node.Aliases[0] != "SW2" {
		t.Errorf("expected aliases [SW2], got %v", node.Aliases)
	}
}

func TestBuildIssueEdges(t *testing.T) {
	issue := LinearIssue{
		ID:          "issue-1",
		Title:       "Test",
		Description: "Test issue",
		State:       LinearState{ID: "state-1", Name: "In Progress", Type: "started"},
		Assignee:    &LinearUser{ID: "user-1", Name: "alice", Email: "a@t.com", DisplayName: "Alice"},
		Labels:      LinearLabels{Nodes: []LinearLabel{{ID: "label-1", Name: "bug"}, {ID: "label-2", Name: "urgent"}}},
		Project:     &LinearProject{ID: "proj-1", Name: "Alpha", URL: "https://linear.app/project/1"},
		Priority:    1,
		CreatedAt:   "2024-01-01T00:00:00Z",
		URL:         "https://linear.app/issue/1",
	}

	edges := BuildIssueEdges(issue)

	// Expected: assigned_to + belongs_to + has_label * 2 + has_status = 5
	if len(edges) != 5 {
		t.Fatalf("expected 5 edges, got %d", len(edges))
	}

	relations := map[string]bool{}
	for _, e := range edges {
		relations[e.Relation] = true
	}
	if !relations["assigned_to"] {
		t.Error("missing assigned_to edge")
	}
	if !relations["belongs_to"] {
		t.Error("missing belongs_to edge")
	}
	if !relations["has_label"] {
		t.Error("missing has_label edge")
	}
	if !relations["has_status"] {
		t.Error("missing has_status edge")
	}

	// Verify edge confidence
	for _, e := range edges {
		if e.Confidence != 0.90 {
			t.Errorf("edge confidence should be 0.90, got %f", e.Confidence)
		}
		if e.Source != "linear" {
			t.Errorf("edge source should be 'linear', got %q", e.Source)
		}
		if e.CreatedBy != "linear_ingest" {
			t.Errorf("edge created_by should be 'linear_ingest', got %q", e.CreatedBy)
		}
	}
}

func TestBuildIssueEdges_NoAssignee(t *testing.T) {
	issue := LinearIssue{
		ID:     "issue-1",
		Title:  "Test",
		State:  LinearState{ID: "state-1", Name: "Todo", Type: "unstarted"},
		Labels: LinearLabels{},
		URL:    "https://linear.app/issue/1",
	}

	edges := BuildIssueEdges(issue)
	// Only has_status edge
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge (has_status), got %d", len(edges))
	}
	if edges[0].Relation != "has_status" {
		t.Errorf("expected has_status, got %q", edges[0].Relation)
	}
}

func TestBuildProjectEdges(t *testing.T) {
	project := LinearProject{
		ID:     "proj-1",
		Name:   "Alpha",
		Lead:   &LinearProjectLead{ID: "user-1", Name: "alice", DisplayName: "Alice"},
		URL:    "https://linear.app/project/1",
		StartDate: "2024-01-01",
	}

	edges := BuildProjectEdges(project)
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge, got %d", len(edges))
	}
	if edges[0].Relation != "led_by" {
		t.Errorf("expected led_by, got %q", edges[0].Relation)
	}
}

func TestBuildProjectEdges_NoLead(t *testing.T) {
	project := LinearProject{
		ID:   "proj-1",
		Name: "Alpha",
		URL:  "https://linear.app/project/1",
	}

	edges := BuildProjectEdges(project)
	if len(edges) != 0 {
		t.Fatalf("expected 0 edges for project with no lead, got %d", len(edges))
	}
}

func TestBuildTeamEdges(t *testing.T) {
	team := LinearTeam{ID: "team-1", Name: "SW2", Key: "SW2"}
	users := []LinearUser{
		{ID: "user-1", Name: "alice", DisplayName: "Alice"},
		{ID: "user-2", Name: "bob", DisplayName: "Bob"},
	}

	edges := BuildTeamEdges(team, users)
	if len(edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(edges))
	}
	for _, e := range edges {
		if e.Relation != "has_member" {
			t.Errorf("expected has_member, got %q", e.Relation)
		}
	}
}

func TestDeterministicUUID(t *testing.T) {
	id1 := nodeID("issue", "abc-123")
	id2 := nodeID("issue", "abc-123")
	if id1 != id2 {
		t.Errorf("deterministic IDs should be equal: %s != %s", id1, id2)
	}

	id3 := nodeID("issue", "def-456")
	if id1 == id3 {
		t.Error("different inputs should produce different IDs")
	}
}

func TestEdgeIDDeterministic(t *testing.T) {
	e1 := edgeID("src-1", "tgt-1", "assigned_to")
	e2 := edgeID("src-1", "tgt-1", "assigned_to")
	if e1 != e2 {
		t.Errorf("edge IDs should be deterministic: %s != %s", e1, e2)
	}

	e3 := edgeID("src-1", "tgt-2", "assigned_to")
	if e1 == e3 {
		t.Error("different edge inputs should produce different IDs")
	}
}

// Verify the full Node type is returned correctly
func TestMapIssueToNode_TypeAssertion(t *testing.T) {
	issue := LinearIssue{
		ID:        "i-1",
		Title:     "Bug",
		State:     LinearState{ID: "s-1", Name: "Todo", Type: "unstarted"},
		CreatedAt: "2024-01-01T00:00:00Z",
		URL:       "https://linear.app/issue/1",
	}

	node := MapIssueToNode(issue)
	_ = model.Node(node) // compile-time type check
}
