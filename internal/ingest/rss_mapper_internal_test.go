package ingest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/hyuncello/kg/internal/model"
)

func TestRSSNodeIDDeterministic(t *testing.T) {
	id1 := rssNodeID("feed", "https://example.com/feed")
	id2 := rssNodeID("feed", "https://example.com/feed")
	if id1 != id2 {
		t.Errorf("same inputs should produce same ID: %s != %s", id1, id2)
	}

	id3 := rssNodeID("feed", "https://example.com/other")
	if id1 == id3 {
		t.Error("different inputs should produce different IDs")
	}

	id4 := rssNodeID("item", "https://example.com/feed")
	if id1 == id4 {
		t.Error("different prefixes should produce different IDs")
	}
}

func TestRSSEdgeIDDeterministic(t *testing.T) {
	e1 := rssEdgeID("src-1", "tgt-1", "published_in")
	e2 := rssEdgeID("src-1", "tgt-1", "published_in")
	if e1 != e2 {
		t.Errorf("same inputs should produce same edge ID: %s != %s", e1, e2)
	}

	e3 := rssEdgeID("src-1", "tgt-2", "published_in")
	if e1 == e3 {
		t.Error("different edge inputs should produce different IDs")
	}
}

func TestStripHTML(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"plain text", "hello world", "hello world"},
		{"single tag", "<p>hello</p>", "hello"},
		{"nested tags", "<div><p>hello</p></div>", "hello"},
		{"with attributes", `<a href="http://x.com">link</a>`, "link"},
		{"multiple tags", "<p>foo</p><p>bar</p>", "foobar"},
		{"empty", "", ""},
		{"tag only", "<br/>", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := stripHTML(tt.input)
			if result != tt.expected {
				t.Errorf("stripHTML(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestRSSContentText(t *testing.T) {
	// Content takes priority over Description
	item := &gofeed.Item{
		Content:     "<p>full content</p>",
		Description: "short desc",
	}
	if got := rssContentText(item); got != "full content" {
		t.Errorf("expected 'full content', got %q", got)
	}

	// Falls back to Description
	item2 := &gofeed.Item{
		Description: "<p>desc only</p>",
	}
	if got := rssContentText(item2); got != "desc only" {
		t.Errorf("expected 'desc only', got %q", got)
	}

	// Empty when neither present
	item3 := &gofeed.Item{}
	if got := rssContentText(item3); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestRSSItemID(t *testing.T) {
	// GUID takes priority
	item := &gofeed.Item{GUID: "guid-123", Link: "http://x.com/1", Title: "T"}
	if got := rssItemID(item); got != "guid-123" {
		t.Errorf("expected GUID 'guid-123', got %q", got)
	}

	// Link is fallback
	item2 := &gofeed.Item{Link: "http://x.com/1", Title: "T"}
	if got := rssItemID(item2); got != "http://x.com/1" {
		t.Errorf("expected link, got %q", got)
	}

	// Title+Published as last resort
	item3 := &gofeed.Item{Title: "T", Published: "2024-01-01"}
	if got := rssItemID(item3); got != "T|2024-01-01" {
		t.Errorf("expected 'T|2024-01-01', got %q", got)
	}
}

func TestRSSPublishedEpoch(t *testing.T) {
	parsed := time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)
	item := &gofeed.Item{PublishedParsed: &parsed}
	expected := "1718452800"
	if got := rssPublishedEpoch(item); got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}

	// Empty when no time
	item2 := &gofeed.Item{}
	if got := rssPublishedEpoch(item2); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestMapFeedToNode(t *testing.T) {
	published := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	feed := &gofeed.Feed{
		Title:       "Tech Blog",
		Description: "A tech blog",
		FeedType:    "rss",
		FeedVersion: "2.0",
		Link:        "https://example.com",
		PublishedParsed: &published,
	}
	feedURL := "https://example.com/rss"

	node := MapFeedToNode(feed, feedURL)

	if node.EntityType != "feed" {
		t.Errorf("expected entity_type 'feed', got %q", node.EntityType)
	}
	if node.Source != "rss" {
		t.Errorf("expected source 'rss', got %q", node.Source)
	}
	if node.SourceURI != feedURL {
		t.Errorf("expected source_uri %q, got %q", feedURL, node.SourceURI)
	}
	if node.Confidence != rssConfidence {
		t.Errorf("expected confidence %f, got %f", rssConfidence, node.Confidence)
	}
	if node.CreatedBy != "rss_ingest" {
		t.Errorf("expected created_by 'rss_ingest', got %q", node.CreatedBy)
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["feedUrl"] != feedURL {
		t.Errorf("expected provenance feedUrl %q, got %v", feedURL, prov["feedUrl"])
	}
	if prov["feedType"] != "rss" {
		t.Errorf("expected provenance feedType 'rss', got %v", prov["feedType"])
	}

	// Deterministic ID
	node2 := MapFeedToNode(feed, feedURL)
	if node.NodeID != node2.NodeID {
		t.Errorf("feed node IDs not deterministic: %s != %s", node.NodeID, node2.NodeID)
	}
}

func TestMapFeedItemToNode(t *testing.T) {
	published := time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)
	item := &gofeed.Item{
		Title:            "Test Article",
		Link:             "https://example.com/article",
		GUID:             "article-123",
		Content:          "<p>This is the article content</p>",
		PublishedParsed:  &published,
		Author:           &gofeed.Person{Name: "Jane Doe"},
		Categories:       []string{"tech", "news"},
	}
	feedURL := "https://example.com/rss"

	node := MapFeedItemToNode(item, feedURL)

	if node.EntityType != "article" {
		t.Errorf("expected entity_type 'article', got %q", node.EntityType)
	}
	if node.Source != "rss" {
		t.Errorf("expected source 'rss', got %q", node.Source)
	}
	if node.SourceURI != "https://example.com/article" {
		t.Errorf("expected source_uri, got %q", node.SourceURI)
	}
	if node.ValidFrom != "1718452800" {
		t.Errorf("expected valid_from '1718452800', got %q", node.ValidFrom)
	}

	// Verify provenance
	var prov map[string]any
	if err := json.Unmarshal([]byte(node.Provenance), &prov); err != nil {
		t.Fatalf("parse provenance: %v", err)
	}
	if prov["guid"] != "article-123" {
		t.Errorf("expected provenance guid 'article-123', got %v", prov["guid"])
	}
	if prov["author"] != "Jane Doe" {
		t.Errorf("expected provenance author 'Jane Doe', got %v", prov["author"])
	}

	// Deterministic ID
	node2 := MapFeedItemToNode(item, feedURL)
	if node.NodeID != node2.NodeID {
		t.Errorf("item node IDs not deterministic: %s != %s", node.NodeID, node2.NodeID)
	}

	// Compile-time type check
	_ = model.Node(node)
}

func TestMapAuthorToNode(t *testing.T) {
	node := MapAuthorToNode("John Smith")

	if node.EntityType != "person" {
		t.Errorf("expected entity_type 'person', got %q", node.EntityType)
	}
	if node.Description != "John Smith" {
		t.Errorf("expected description 'John Smith', got %q", node.Description)
	}
	if node.Source != "rss" {
		t.Errorf("expected source 'rss', got %q", node.Source)
	}
	if len(node.Aliases) != 1 || node.Aliases[0] != "John Smith" {
		t.Errorf("expected aliases ['John Smith'], got %v", node.Aliases)
	}

	// Deterministic
	node2 := MapAuthorToNode("John Smith")
	if node.NodeID != node2.NodeID {
		t.Errorf("author node IDs not deterministic")
	}
}

func TestBuildFeedItemEdges(t *testing.T) {
	published := time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)
	item := &gofeed.Item{
		Title:           "Test Article",
		Link:            "https://example.com/article",
		GUID:            "article-123",
		PublishedParsed: &published,
		Author:          &gofeed.Person{Name: "Jane Doe"},
	}
	feedURL := "https://example.com/rss"

	edges := BuildFeedItemEdges(item, feedURL)

	// Expected: published_in + authored_by = 2
	if len(edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(edges))
	}

	relations := map[string]int{}
	for _, e := range edges {
		relations[e.Relation]++
		if e.Source != "rss" {
			t.Errorf("edge source should be 'rss', got %q", e.Source)
		}
		if e.CreatedBy != "rss_ingest" {
			t.Errorf("edge created_by should be 'rss_ingest', got %q", e.CreatedBy)
		}
	}

	if relations["published_in"] != 1 {
		t.Errorf("expected 1 published_in edge, got %d", relations["published_in"])
	}
	if relations["authored_by"] != 1 {
		t.Errorf("expected 1 authored_by edge, got %d", relations["authored_by"])
	}
}

func TestBuildFeedItemEdges_NoAuthor(t *testing.T) {
	item := &gofeed.Item{
		Title: "No Author Article",
		Link:  "https://example.com/no-author",
		GUID:  "no-author-123",
	}
	feedURL := "https://example.com/rss"

	edges := BuildFeedItemEdges(item, feedURL)

	// Expected: published_in only (no authored_by)
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge (published_in), got %d", len(edges))
	}
	if edges[0].Relation != "published_in" {
		t.Errorf("expected published_in, got %q", edges[0].Relation)
	}
}

func TestBuildFeedItemEdges_MultipleAuthors(t *testing.T) {
	item := &gofeed.Item{
		Title:   "Multi Author",
		Link:    "https://example.com/multi",
		GUID:    "multi-123",
		Authors: []*gofeed.Person{{Name: "Alice"}, {Name: "Bob"}},
	}
	feedURL := "https://example.com/rss"

	edges := BuildFeedItemEdges(item, feedURL)

	// Expected: published_in + authored_by(Alice) + authored_by(Bob) = 3
	if len(edges) != 3 {
		t.Fatalf("expected 3 edges, got %d", len(edges))
	}

	authoredByCount := 0
	for _, e := range edges {
		if e.Relation == "authored_by" {
			authoredByCount++
		}
	}
	if authoredByCount != 2 {
		t.Errorf("expected 2 authored_by edges, got %d", authoredByCount)
	}
}

func TestBuildFeedEdges(t *testing.T) {
	feed := &gofeed.Feed{
		Items: []*gofeed.Item{
			{Author: &gofeed.Person{Name: "Alice"}},
			{Author: &gofeed.Person{Name: "Bob"}},
			{Author: &gofeed.Person{Name: "Alice"}}, // duplicate
		},
	}
	feedURL := "https://example.com/rss"

	edges := BuildFeedEdges(feed, feedURL)

	// Expected: has_author(Alice) + has_author(Bob) = 2 (Alice deduped)
	if len(edges) != 2 {
		t.Fatalf("expected 2 edges (deduped authors), got %d", len(edges))
	}

	for _, e := range edges {
		if e.Relation != "has_author" {
			t.Errorf("expected has_author, got %q", e.Relation)
		}
	}
}

func TestFeedItemAuthors(t *testing.T) {
	// Single author
	item := &gofeed.Item{Author: &gofeed.Person{Name: "Alice"}}
	authors := feedItemAuthors(item)
	if len(authors) != 1 || authors[0] != "Alice" {
		t.Errorf("expected ['Alice'], got %v", authors)
	}

	// Multiple authors
	item2 := &gofeed.Item{
		Author:  &gofeed.Person{Name: "Alice"},
		Authors: []*gofeed.Person{{Name: "Bob"}, {Name: "Charlie"}},
	}
	authors2 := feedItemAuthors(item2)
	if len(authors2) != 3 {
		t.Errorf("expected 3 authors, got %d: %v", len(authors2), authors2)
	}

	// No authors
	item3 := &gofeed.Item{}
	authors3 := feedItemAuthors(item3)
	if len(authors3) != 0 {
		t.Errorf("expected 0 authors, got %d: %v", len(authors3), authors3)
	}
}

func TestParseOPML(t *testing.T) {
	opmlData := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <head><title>Engineering Blogs</title></head>
  <body>
    <outline type="rss" text="Netflix" title="Netflix" xmlUrl="https://netflix.com/feed">
      <outline type="rss" text="Netflix Tech" title="Netflix Tech" xmlUrl="https://netflix.com/tech/feed"/>
    </outline>
    <outline type="rss" text="Uber" title="Uber" xmlUrl="https://uber.com/feed"/>
    <outline type="link" text="No Feed" title="No Feed" htmlUrl="https://nofeed.com"/>
  </body>
</opml>`)

	urls := ParseOPML(opmlData)
	// Expected: netflix.com/feed, netflix.com/tech/feed, uber.com/feed (3, no nofeed.com)
	if len(urls) != 3 {
		t.Fatalf("expected 3 URLs, got %d: %v", len(urls), urls)
	}

	expected := map[string]bool{
		"https://netflix.com/feed":      true,
		"https://netflix.com/tech/feed": true,
		"https://uber.com/feed":         true,
	}
	for _, u := range urls {
		if !expected[u] {
			t.Errorf("unexpected URL: %s", u)
		}
	}
}

func TestParseOPML_Empty(t *testing.T) {
	urls := ParseOPML([]byte(""))
	if urls != nil {
		t.Errorf("expected nil for empty OPML, got %v", urls)
	}
}

func TestParseDevblogYAML(t *testing.T) {
	yamlData := []byte(`
- url: https://blog1.com
  name: Blog1
  rss: https://blog1.com/rss
- url: https://blog2.com
  name: Blog2
  rss: https://blog2.com/rss
- url: https://blog3.com
  name: Blog3
`)

	urls := ParseDevblogYAML(yamlData)
	// Expected: 2 URLs (blog3 has no rss field)
	if len(urls) != 2 {
		t.Fatalf("expected 2 URLs, got %d: %v", len(urls), urls)
	}

	if urls[0] != "https://blog1.com/rss" {
		t.Errorf("expected first URL 'https://blog1.com/rss', got %q", urls[0])
	}
	if urls[1] != "https://blog2.com/rss" {
		t.Errorf("expected second URL 'https://blog2.com/rss', got %q", urls[1])
	}
}

func TestParseDevblogYAML_Empty(t *testing.T) {
	urls := ParseDevblogYAML([]byte(""))
	if urls != nil {
		t.Errorf("expected nil for empty YAML, got %v", urls)
	}
}

func TestRSSNewIngester(t *testing.T) {
	feeds := []string{"https://example.com/feed"}
	ingester := NewRSSIngester(feeds, 10, true)

	if ingester == nil {
		t.Fatal("expected non-nil ingester")
	}
	if len(ingester.feedURLs) != 1 {
		t.Errorf("expected 1 feed URL, got %d", len(ingester.feedURLs))
	}
	if ingester.limit != 10 {
		t.Errorf("expected limit 10, got %d", ingester.limit)
	}
	if !ingester.dryRun {
		t.Error("expected dryRun true")
	}
	if ingester.concurrency != 5 {
		t.Errorf("expected default concurrency 5, got %d", ingester.concurrency)
	}
}

func TestRSSIngester_SetOPMLAndDevblog(t *testing.T) {
	ingester := NewRSSIngester(nil, 0, false)
	ingester.SetOPMLURL("https://example.com/feeds.opml")
	ingester.SetDevblogYAMLURL("https://example.com/devblog.yml")
	ingester.SetConcurrency(10)

	if ingester.opmlURL != "https://example.com/feeds.opml" {
		t.Errorf("expected opmlURL set, got %q", ingester.opmlURL)
	}
	if ingester.devblogURL != "https://example.com/devblog.yml" {
		t.Errorf("expected devblogURL set, got %q", ingester.devblogURL)
	}
	if ingester.concurrency != 10 {
		t.Errorf("expected concurrency 10, got %d", ingester.concurrency)
	}
}
