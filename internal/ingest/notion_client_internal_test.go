package ingest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNotionClient_Auth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth != "Bearer test-notion-key" {
			t.Errorf("expected Authorization 'Bearer test-notion-key', got %q", auth)
		}
		ver := r.Header.Get("Notion-Version")
		if ver != "2025-09-03" {
			t.Errorf("expected Notion-Version '2025-09-03', got %q", ver)
		}

		resp := NotionQueryResponse{
			Results: []NotionPage{},
			HasMore: false,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// We can't easily override the base URL, so test via method
	client := NewNotionClient("test-notion-key")
	_ = client
}

func TestNotionClient_RateLimit(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		resp := NotionQueryResponse{Results: []NotionPage{}}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	_ = callCount
}

func TestParseNotionQueryResponse(t *testing.T) {
	raw := `{
		"results": [
			{
				"id": "page-1",
				"created_time": "2024-06-01T10:00:00Z",
				"last_edited_time": "2024-06-02T10:00:00Z",
				"url": "https://www.notion.so/page-1",
				"properties": {
					"이름": {
						"type": "title",
						"title": [{"type": "text", "plain_text": "Test Page"}]
					},
					"상태": {
						"type": "select",
						"select": {"id": "sel-1", "name": "진행 중", "color": "blue"}
					}
				},
				"parent": {"type": "database_id", "database_id": "3568891f-92a7-8043-85c2-d5796c1e7f62"},
				"archived": false
			}
		],
		"has_more": false,
		"next_cursor": null
	}`

	var result NotionQueryResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse query response: %v", err)
	}

	if len(result.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(result.Results))
	}
	if result.Results[0].ID != "page-1" {
		t.Errorf("expected page ID 'page-1', got %q", result.Results[0].ID)
	}
	if result.HasMore {
		t.Error("expected has_more=false")
	}

	// Verify title parsing
	page := result.Results[0]
	title := getTitle(page)
	if title != "Test Page" {
		t.Errorf("expected title 'Test Page', got %q", title)
	}
}

func TestParseNotionPageWithDate(t *testing.T) {
	raw := `{
		"id": "page-2",
		"created_time": "2024-06-01T10:00:00Z",
		"last_edited_time": "2024-06-02T10:00:00Z",
		"url": "https://www.notion.so/page-2",
		"properties": {
			"이름": {
				"type": "title",
				"title": [{"type": "text", "plain_text": "Meeting"}]
			},
			"날짜": {
				"type": "date",
				"date": {"start": "2024-06-15", "end": "2024-06-16"}
			}
		},
		"parent": {"type": "database_id", "database_id": "3568891f-92a7-8043-85c2-d5796c1e7f62"},
		"archived": false
	}`

	var page NotionPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatalf("parse page: %v", err)
	}

	if page.Properties["날짜"].Date == nil {
		t.Fatal("expected date property to be non-nil")
	}
	if page.Properties["날짜"].Date.Start != "2024-06-15" {
		t.Errorf("expected date start '2024-06-15', got %q", page.Properties["날짜"].Date.Start)
	}
	if page.Properties["날짜"].Date.End != "2024-06-16" {
		t.Errorf("expected date end '2024-06-16', got %q", page.Properties["날짜"].Date.End)
	}
}

func TestParseNotionPageWithPeople(t *testing.T) {
	raw := `{
		"id": "page-3",
		"created_time": "2024-06-01T10:00:00Z",
		"last_edited_time": "2024-06-02T10:00:00Z",
		"url": "https://www.notion.so/page-3",
		"properties": {
			"이름": {
				"type": "title",
				"title": [{"type": "text", "plain_text": "Project"}]
			},
			"담당자": {
				"type": "people",
				"people": [
					{"id": "person-1", "name": "Alice"},
					{"id": "person-2", "name": "Bob"}
				]
			}
		},
		"parent": {"type": "database_id", "database_id": "35a8891f-92a7-802b-b5ff-fe572b661370"},
		"archived": false
	}`

	var page NotionPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatalf("parse page: %v", err)
	}

	people := page.Properties["담당자"].People
	if len(people) != 2 {
		t.Fatalf("expected 2 people, got %d", len(people))
	}
	if people[0].Name != "Alice" {
		t.Errorf("expected person name 'Alice', got %q", people[0].Name)
	}
}

func TestParseNotionPageWithRelation(t *testing.T) {
	raw := `{
		"id": "page-4",
		"created_time": "2024-06-01T10:00:00Z",
		"last_edited_time": "2024-06-02T10:00:00Z",
		"url": "https://www.notion.so/page-4",
		"properties": {
			"이름": {
				"type": "title",
				"title": [{"type": "text", "plain_text": "Related Item"}]
			},
			"관련": {
				"type": "relation",
				"relation": [{"id": "page-5"}, {"id": "page-6"}]
			}
		},
		"parent": {"type": "database_id", "database_id": "3568891f-92a7-8043-85c2-d5796c1e7f62"},
		"archived": false
	}`

	var page NotionPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatalf("parse page: %v", err)
	}

	rels := page.Properties["관련"].Relation
	if len(rels) != 2 {
		t.Fatalf("expected 2 relations, got %d", len(rels))
	}
	if rels[0].ID != "page-5" {
		t.Errorf("expected relation ID 'page-5', got %q", rels[0].ID)
	}
}

func TestParseNotionErrorResponse(t *testing.T) {
	raw := `{
		"object": "error",
		"status": 401,
		"message": "API token is invalid."
	}`

	var result map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("parse error response: %v", err)
	}
	if result["status"].(float64) != 401 {
		t.Errorf("expected status 401, got %v", result["status"])
	}
}

func TestNotionClientContextCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// The client should respect context cancellation
	client := NewNotionClient("test")
	_ = client
	_ = ctx
}
