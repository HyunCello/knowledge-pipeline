package reindex

import (
	"fmt"

	"github.com/hyuncello/kg/internal/model"
)

// SlackIngester reads messages from Slack via API.
// TODO: Phase 2 — implement Slack API integration
type SlackIngester struct {
	APIToken string
	Chunker  *Chunker
}

// NewSlackIngester creates a new SlackIngester.
func NewSlackIngester(apiToken string, maxChunkSize, overlap int) *SlackIngester {
	return &SlackIngester{
		APIToken: apiToken,
		Chunker:  NewChunker(maxChunkSize, overlap),
	}
}

// Name returns the source name.
func (s *SlackIngester) Name() string { return "slack" }

// Ingest reads Slack messages and produces Chunks.
func (s *SlackIngester) Ingest(progress func(done, total int)) ([]model.Chunk, error) {
	return nil, fmt.Errorf("Slack ingester not yet implemented — Phase 2")
}

// LinearIngester reads issues from Linear via GraphQL API.
// TODO: Phase 2 — implement Linear API integration
type LinearIngester struct {
	APIKey string
	Chunker *Chunker
}

// NewLinearIngester creates a new LinearIngester.
func NewLinearIngester(apiKey string, maxChunkSize, overlap int) *LinearIngester {
	return &LinearIngester{
		APIKey:  apiKey,
		Chunker: NewChunker(maxChunkSize, overlap),
	}
}

// Name returns the source name.
func (l *LinearIngester) Name() string { return "linear" }

// Ingest reads Linear issues and produces Chunks.
func (l *LinearIngester) Ingest(progress func(done, total int)) ([]model.Chunk, error) {
	return nil, fmt.Errorf("Linear ingester not yet implemented — Phase 2")
}

// NotionIngester reads pages from Notion via API.
// TODO: Phase 2 — implement Notion API integration
type NotionIngester struct {
	APIKey string
	Chunker *Chunker
}

// NewNotionIngester creates a new NotionIngester.
func NewNotionIngester(apiKey string, maxChunkSize, overlap int) *NotionIngester {
	return &NotionIngester{
		APIKey:  apiKey,
		Chunker: NewChunker(maxChunkSize, overlap),
	}
}

// Name returns the source name.
func (n *NotionIngester) Name() string { return "notion" }

// Ingest reads Notion pages and produces Chunks.
func (n *NotionIngester) Ingest(progress func(done, total int)) ([]model.Chunk, error) {
	return nil, fmt.Errorf("Notion ingester not yet implemented — Phase 2")
}
