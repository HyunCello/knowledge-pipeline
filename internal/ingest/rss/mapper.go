package rss

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mmcdole/gofeed"
	"github.com/hyuncello/kg/internal/model"
)

const (
	rssSource     = "rss"
	rssConfidence = 0.75
	rssRank       = "normal"
	rssCreatedBy  = "rss_ingest"
)

// rssNamespace is a dedicated UUID v5 namespace for RSS entities to avoid
// collisions with other ingesters' namespaces.
var rssNamespace = uuid.MustParse("6ba7b814-9dad-11d1-80b4-00c04fd430c8") // URL namespace variant

// rssNodeID generates a deterministic node ID for an RSS entity.
func rssNodeID(prefix, id string) string {
	return uuid.NewSHA1(rssNamespace, []byte(fmt.Sprintf("rss:%s:%s", prefix, id))).String()
}

// rssEdgeID generates a deterministic edge ID for an RSS relation.
func rssEdgeID(srcID, tgtID, relation string) string {
	return uuid.NewSHA1(rssNamespace, []byte(fmt.Sprintf("rss-edge:%s:%s:%s", srcID, relation, tgtID))).String()
}

// rssItemID returns a stable ID for a feed item, preferring the GUID/Link.
func rssItemID(item *gofeed.Item) string {
	if item.GUID != "" {
		return item.GUID
	}
	if item.Link != "" {
		return item.Link
	}
	// Fallback: title + published date
	return item.Title + "|" + item.Published
}

// rssPublishedTime returns the best publication time for an item.
func rssPublishedTime(item *gofeed.Item) time.Time {
	if item.PublishedParsed != nil {
		return *item.PublishedParsed
	}
	if item.UpdatedParsed != nil {
		return *item.UpdatedParsed
	}
	return time.Time{}
}

// rssPublishedEpoch returns the published time as a Unix epoch seconds string.
func rssPublishedEpoch(item *gofeed.Item) string {
	t := rssPublishedTime(item)
	if t.IsZero() {
		return ""
	}
	return fmt.Sprintf("%d", t.Unix())
}

// rssContentText extracts the best text content from a feed item:
// prefers Content, then Description, falling back to empty.
func rssContentText(item *gofeed.Item) string {
	if item.Content != "" {
		return stripHTML(item.Content)
	}
	if item.Description != "" {
		return stripHTML(item.Description)
	}
	return ""
}

// stripHTML removes simple HTML tags from a string. gofeed already provides
// plain text in many cases, but Content/Description may contain HTML.
func stripHTML(s string) string {
	// Quick-and-dirty HTML tag stripper. For RSS content this is sufficient
	// since we only need clean text for chunking/embedding.
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	// Collapse whitespace
	out := strings.Join(strings.Fields(b.String()), " ")
	return out
}

// MapFeedToNode converts an RSS feed (channel) to a KG Node.
func MapFeedToNode(feed *gofeed.Feed, feedURL string) model.Node {
	title := feed.Title
	if title == "" {
		title = feedURL
	}
	desc := feed.Title
	if feed.Description != "" {
		desc = feed.Title + " — " + feed.Description
	}

	prov := map[string]any{
		"feedUrl":     feedURL,
		"feedTitle":   feed.Title,
		"feedType":    feed.FeedType,
		"feedVersion": feed.FeedVersion,
		"link":        feed.Link,
	}
	if feed.PublishedParsed != nil {
		prov["published"] = feed.PublishedParsed.Format(time.RFC3339)
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      rssNodeID("feed", feedURL),
		Name:        feed.Title,
		EntityType:  "feed",
		Description: desc,
		Source:      rssSource,
		Category:    "",
		Confidence:  rssConfidence,
		Rank:        rssRank,
		CreatedBy:   rssCreatedBy,
		SourceURI:   feedURL,
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{title},
		MergeCount:  0,
	}
}

// MapFeedItemToNode converts a gofeed.Item to a KG Node.
// feedNodeID is the deterministic node ID of the parent feed.
func MapFeedItemToNode(item *gofeed.Item, feedURL string) model.Node {
	id := rssItemID(item)
	title := item.Title
	if title == "" {
		title = id
	}

	// Description: title + content preview
	desc := title
	content := rssContentText(item)
	if content != "" {
		preview := content
		if len([]rune(preview)) > 500 {
			preview = string([]rune(preview)[:500])
		}
		desc = title + " — " + preview
	}

	sourceURI := item.Link
	if sourceURI == "" {
		sourceURI = feedURL
	}

	prov := map[string]any{
		"guid":    id,
		"link":    item.Link,
		"feedUrl": feedURL,
		"title":   item.Title,
	}
	if item.Author != nil {
		prov["author"] = item.Author.Name
	}
	authors := feedItemAuthors(item)
	if len(authors) > 0 {
		prov["authors"] = authors
	}
	if len(item.Categories) > 0 {
		prov["categories"] = item.Categories
	}
	provJSON, _ := json.Marshal(prov)

	aliases := []string{}
	if title != id {
		aliases = append(aliases, title)
	}

	return model.Node{
		NodeID:      rssNodeID("item", id),
		Name:        item.Title,
		EntityType:  "article",
		Description: desc,
		Source:      rssSource,
		Category:    "",
		Confidence:  rssConfidence,
		Rank:        rssRank,
		CreatedBy:   rssCreatedBy,
		SourceURI:   sourceURI,
		ValidFrom:   rssPublishedEpoch(item),
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     aliases,
		MergeCount:  0,
	}
}

// feedItemAuthors extracts author names from a feed item.
func feedItemAuthors(item *gofeed.Item) []string {
	var authors []string
	if item.Author != nil && item.Author.Name != "" {
		authors = append(authors, item.Author.Name)
	}
	for _, a := range item.Authors {
		if a.Name != "" {
			authors = append(authors, a.Name)
		}
	}
	return authors
}

// MapAuthorToNode converts an RSS author name to a KG Node.
func MapAuthorToNode(name string) model.Node {
	prov := map[string]any{
		"name": name,
	}
	provJSON, _ := json.Marshal(prov)

	return model.Node{
		NodeID:      rssNodeID("author", name),
		Name:        name,
		EntityType:  "person",
		Description: name,
		Source:      rssSource,
		Category:    "",
		Confidence:  rssConfidence,
		Rank:        rssRank,
		CreatedBy:   rssCreatedBy,
		SourceURI:   "",
		ValidFrom:   "",
		ValidTo:     "",
		Provenance:  string(provJSON),
		Aliases:     []string{name},
		MergeCount:  0,
	}
}

// --- Edge builders ---

// rssNewEdge creates a base RSS edge with common fields.
func rssNewEdge(srcID, tgtID, relation, description, sourceURI, validFrom string) model.Edge {
	return model.Edge{
		EdgeID:            rssEdgeID(srcID, tgtID, relation),
		SourceID:          srcID,
		TargetID:          tgtID,
		Relation:          relation,
		Description:       description,
		Weight:            1.0,
		Source:            rssSource,
		Category:          "",
		Confidence:        rssConfidence,
		Rank:              rssRank,
		CreatedBy:         rssCreatedBy,
		SourceURI:         sourceURI,
		ValidFrom:         validFrom,
		ValidTo:           "",
		Provenance:        "{}",
		ConflictResolution: "",
		Competing:         "",
	}
}

// BuildFeedItemEdges creates edges for a feed item:
//   - published_in: item → feed
//   - authored_by: item → author (one per author)
func BuildFeedItemEdges(item *gofeed.Item, feedURL string) []model.Edge {
	var edges []model.Edge
	itemNodeID := rssNodeID("item", rssItemID(item))
	feedNodeID := rssNodeID("feed", feedURL)
	validFrom := rssPublishedEpoch(item)
	sourceURI := item.Link
	if sourceURI == "" {
		sourceURI = feedURL
	}

	// published_in — item → feed
	edges = append(edges, rssNewEdge(
		itemNodeID, feedNodeID, "published_in",
		fmt.Sprintf("Article published in feed %s", feedURL),
		sourceURI, validFrom,
	))

	// authored_by — item → author
	authors := feedItemAuthors(item)
	for _, author := range authors {
		authorNodeID := rssNodeID("author", author)
		edges = append(edges, rssNewEdge(
			itemNodeID, authorNodeID, "authored_by",
			fmt.Sprintf("Article authored by %s", author),
			sourceURI, validFrom,
		))
	}

	return edges
}

// BuildFeedEdges creates edges for a feed (feed → author) for all unique authors.
func BuildFeedEdges(feed *gofeed.Feed, feedURL string) []model.Edge {
	var edges []model.Edge
	feedNodeID := rssNodeID("feed", feedURL)

	seen := make(map[string]bool)
	for _, item := range feed.Items {
		for _, author := range feedItemAuthors(item) {
			if seen[author] {
				continue
			}
			seen[author] = true
			authorNodeID := rssNodeID("author", author)
			edges = append(edges, rssNewEdge(
				feedNodeID, authorNodeID, "has_author",
				fmt.Sprintf("Feed has author %s", author),
				feedURL, "",
			))
		}
	}
	return edges
}
