package ingest

import (
	"encoding/json"
	"testing"

	"github.com/hyuncello/kg/internal/model"
)

func makeTestPage(id, title, dbID string) NotionPage {
	return NotionPage{
		ID:          id,
		CreatedTime: "2024-06-01T10:00:00Z",
		UpdatedTime: "2024-06-02T10:00:00Z",
		URL:         "https://www.notion.so/" + id,
		Properties: map[string]NotionProp{
			"이름": {
				Type:  "title",
				Title: []NotionRichText{{Type: "text", PlainText: title}},
			},
		},
		Parent: NotionParent{
			Type:       "database_id",
			DatabaseID: dbID,
		},
	}
}

func TestMapPageToNode_ScheduleDB(t *testing.T) {
	page := makeTestPage("page-1", "Test Schedule", "3568891f-92a7-8043-85c2-d5796c1e7f62")

	node := MapPageToNode(page)

	if node.EntityType != "schedule" {
		t.Errorf("expected type 'schedule', got %q", node.EntityType)
	}
	if node.Source != "notion" {
		t.Errorf("expected source 'notion', got %q", node.Source)
	}
	if node.Confidence != 0.85 {
		t.Errorf("expected confidence 0.85, got %f", node.Confidence)
	}
	if node.CreatedBy != "notion_ingest" {
		t.Errorf("expected created_by 'notion_ingest', got %q", node.CreatedBy)
	}
	if node.Category != "schedule" {
		t.Errorf("expected category 'schedule', got %q", node.Category)
	}
	if node.SourceURI != "https://www.notion.so/page-1" {
		t.Errorf("expected source_uri 'https://www.notion.so/page-1', got %q", node.SourceURI)
	}
	if node.Rank != "normal" {
		t.Errorf("expected rank normal, got %s", node.Rank)
	}
}

func TestMapPageToNode_ReviewDB(t *testing.T) {
	page := makeTestPage("page-2", "Test Review", "35a8891f-92a7-802b-b5ff-fe572b661370")

	node := MapPageToNode(page)

	if node.EntityType != "review" {
		t.Errorf("expected type 'review', got %q", node.EntityType)
	}
	if node.Category != "review" {
		t.Errorf("expected category 'review', got %q", node.Category)
	}
}

func TestMapPageToNode_UnknownDB(t *testing.T) {
	page := makeTestPage("page-3", "Other Page", "unknown-db-id")

	node := MapPageToNode(page)

	if node.EntityType != "page" {
		t.Errorf("expected type 'page' for unknown DB, got %q", node.EntityType)
	}
	if node.Category != "page" {
		t.Errorf("expected category 'page' for unknown DB, got %q", node.Category)
	}
}

func TestMapPageToNode_WithDate(t *testing.T) {
	page := makeTestPage("page-4", "Dated Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["날짜"] = NotionProp{
		Type: "date",
		Date: &NotionDate{Start: "2024-06-15", End: "2024-06-16"},
	}

	node := MapPageToNode(page)

	if node.ValidFrom != "2024-06-15" {
		t.Errorf("expected valid_from '2024-06-15', got %q", node.ValidFrom)
	}
	if node.ValidTo != "2024-06-16" {
		t.Errorf("expected valid_to '2024-06-16', got %q", node.ValidTo)
	}
}

func TestMapPageToNode_Provenance(t *testing.T) {
	page := makeTestPage("page-5", "Provenance Test", "3568891f-92a7-8043-85c2-d5796c1e7f62")

	node := MapPageToNode(page)

	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["notionId"] != "page-5" {
		t.Errorf("expected provenance notionId 'page-5', got %v", prov["notionId"])
	}
	if prov["databaseId"] != "3568891f-92a7-8043-85c2-d5796c1e7f62" {
		t.Errorf("expected provenance databaseId, got %v", prov["databaseId"])
	}
}

func TestMapPageToNode_DeterministicID(t *testing.T) {
	page := makeTestPage("page-6", "Deterministic", "3568891f-92a7-8043-85c2-d5796c1e7f62")

	node1 := MapPageToNode(page)
	node2 := MapPageToNode(page)

	if node1.NodeID != node2.NodeID {
		t.Errorf("node IDs should be deterministic: %s != %s", node1.NodeID, node2.NodeID)
	}

	// Different page should produce different ID
	page2 := makeTestPage("page-7", "Different", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	node3 := MapPageToNode(page2)
	if node1.NodeID == node3.NodeID {
		t.Error("different pages should produce different IDs")
	}
}

func TestMapPageToNode_SelectType(t *testing.T) {
	page := makeTestPage("page-8", "Type Test", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["유형"] = NotionProp{
		Type:   "select",
		Select: &NotionSelect{ID: "sel-1", Name: "meeting", Color: "blue"},
	}

	node := MapPageToNode(page)

	if node.EntityType != "meeting" {
		t.Errorf("expected type 'meeting' from select, got %q", node.EntityType)
	}
}

func TestMapDatabaseToNode(t *testing.T) {
	db := NotionDatabase{
		ID:  "3568891f-92a7-8043-85c2-d5796c1e7f62",
		URL: "https://www.notion.so/3568891f",
		Title: []NotionRichText{{Type: "text", PlainText: "조회 DB"}},
	}

	node := MapDatabaseToNode(db)

	if node.EntityType != "database" {
		t.Errorf("expected type 'database', got %q", node.EntityType)
	}
	if node.Source != "notion" {
		t.Errorf("expected source 'notion', got %q", node.Source)
	}
	if node.Confidence != 0.85 {
		t.Errorf("expected confidence 0.85, got %f", node.Confidence)
	}
	if node.Category != "schedule" {
		t.Errorf("expected category 'schedule', got %q", node.Category)
	}
}

func TestBuildPageEdges_WithPeople(t *testing.T) {
	page := makeTestPage("page-10", "People Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["담당자"] = NotionProp{
		Type: "people",
		People: []NotionPerson{
			{ID: "person-1", Name: "Alice"},
			{ID: "person-2", Name: "Bob"},
		},
	}

	edges := BuildPageEdges(page)

	// 2 person edges + 1 belongs_to edge = 3
	if len(edges) < 3 {
		t.Fatalf("expected at least 3 edges (2 people + 1 belongs_to), got %d", len(edges))
	}

	// Check for has_person edges
	personEdges := 0
	for _, e := range edges {
		if e.Relation == "has_person" {
			personEdges++
		}
	}
	if personEdges != 2 {
		t.Errorf("expected 2 has_person edges, got %d", personEdges)
	}

	// Verify edge confidence
	for _, e := range edges {
		if e.Confidence != 0.85 {
			t.Errorf("edge confidence should be 0.85, got %f", e.Confidence)
		}
		if e.Source != "notion" {
			t.Errorf("edge source should be 'notion', got %q", e.Source)
		}
		if e.CreatedBy != "notion_ingest" {
			t.Errorf("edge created_by should be 'notion_ingest', got %q", e.CreatedBy)
		}
	}
}

func TestBuildPageEdges_WithRelation(t *testing.T) {
	page := makeTestPage("page-11", "Related Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["관련"] = NotionProp{
		Type: "relation",
		Relation: []NotionRelationRef{
			{ID: "page-20"},
			{ID: "page-21"},
		},
	}

	edges := BuildPageEdges(page)

	relatedEdges := 0
	for _, e := range edges {
		if e.Relation == "related_to" {
			relatedEdges++
		}
	}
	if relatedEdges != 2 {
		t.Errorf("expected 2 related_to edges, got %d", relatedEdges)
	}
}

func TestBuildPageEdges_BelongsToDatabase(t *testing.T) {
	page := makeTestPage("page-12", "DB Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")

	edges := BuildPageEdges(page)

	foundBelongsTo := false
	for _, e := range edges {
		if e.Relation == "belongs_to" {
			foundBelongsTo = true
			expectedTgt := notionNodeID("database", "3568891f-92a7-8043-85c2-d5796c1e7f62")
			if e.TargetID != expectedTgt {
				t.Errorf("belongs_to target should be %s, got %s", expectedTgt, e.TargetID)
			}
		}
	}
	if !foundBelongsTo {
		t.Error("expected belongs_to edge for page with database parent")
	}
}

func TestBuildPersonNodes(t *testing.T) {
	page := makeTestPage("page-13", "Person Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["담당자"] = NotionProp{
		Type: "people",
		People: []NotionPerson{
			{ID: "person-1", Name: "Alice", Email: "alice@test.com"},
		},
	}

	nodes := BuildPersonNodes(page)

	if len(nodes) != 1 {
		t.Fatalf("expected 1 person node, got %d", len(nodes))
	}
	if nodes[0].EntityType != "person" {
		t.Errorf("expected type 'person', got %q", nodes[0].EntityType)
	}
	if nodes[0].Description != "Alice" {
		t.Errorf("expected description 'Alice', got %q", nodes[0].Description)
	}
	if nodes[0].Source != "notion" {
		t.Errorf("expected source 'notion', got %q", nodes[0].Source)
	}
	if nodes[0].Confidence != 0.85 {
		t.Errorf("expected confidence 0.85, got %f", nodes[0].Confidence)
	}
}

func TestBuildPersonNodes_Dedup(t *testing.T) {
	page := makeTestPage("page-14", "Dedup Page", "3568891f-92a7-8043-85c2-d5796c1e7f62")
	page.Properties["담당자"] = NotionProp{
		Type: "people",
		People: []NotionPerson{
			{ID: "person-1", Name: "Alice"},
		},
	}
	page.Properties["참여자"] = NotionProp{
		Type: "people",
		People: []NotionPerson{
			{ID: "person-1", Name: "Alice"}, // same person, should dedup
		},
	}

	nodes := BuildPersonNodes(page)

	if len(nodes) != 1 {
		t.Errorf("expected 1 person node (deduped), got %d", len(nodes))
	}
}

func TestNotionEdgeID_Deterministic(t *testing.T) {
	e1 := notionEdgeID("src-1", "tgt-1", "related_to")
	e2 := notionEdgeID("src-1", "tgt-1", "related_to")
	if e1 != e2 {
		t.Errorf("edge IDs should be deterministic: %s != %s", e1, e2)
	}

	e3 := notionEdgeID("src-1", "tgt-2", "related_to")
	if e1 == e3 {
		t.Error("different edge inputs should produce different IDs")
	}
}

func TestMapPageToNode_TypeAssertion(t *testing.T) {
	page := makeTestPage("page-15", "Type Check", "3568891f-92a7-8043-85c2-d5796c1e7f62")

	node := MapPageToNode(page)
	_ = model.Node(node) // compile-time type check
}

func TestGetPropertyHelpers(t *testing.T) {
	page := NotionPage{
		Properties: map[string]NotionProp{
			"이름": {
				Type:  "title",
				Title: []NotionRichText{{Type: "text", PlainText: "Hello"}},
			},
			"상태": {
				Type:   "select",
				Select: &NotionSelect{Name: "진행 중"},
			},
			"날짜": {
				Type: "date",
				Date: &NotionDate{Start: "2024-01-01", End: "2024-01-02"},
			},
			"담당자": {
				Type:   "people",
				People: []NotionPerson{{ID: "p1", Name: "Alice"}},
			},
			"관련": {
				Type:     "relation",
				Relation: []NotionRelationRef{{ID: "r1"}},
			},
			"링크": {
				Type: "url",
				URL:  "https://example.com",
			},
		},
	}

	if getTitle(page) != "Hello" {
		t.Errorf("expected title 'Hello', got %q", getTitle(page))
	}
	if getSelect(page, "상태") != "진행 중" {
		t.Errorf("expected select '진행 중', got %q", getSelect(page, "상태"))
	}
	start, end := getDate(page, "날짜")
	if start != "2024-01-01" || end != "2024-01-02" {
		t.Errorf("expected date 2024-01-01 ~ 2024-01-02, got %s ~ %s", start, end)
	}
	if len(getPeople(page, "담당자")) != 1 {
		t.Errorf("expected 1 person, got %d", len(getPeople(page, "담당자")))
	}
	if len(getRelations(page, "관련")) != 1 {
		t.Errorf("expected 1 relation, got %d", len(getRelations(page, "관련")))
	}
	if getURLProp(page, "링크") != "https://example.com" {
		t.Errorf("expected URL 'https://example.com', got %q", getURLProp(page, "링크"))
	}
}
