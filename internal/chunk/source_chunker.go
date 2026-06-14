package chunk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// SourceDoc represents a document to be chunked from an external source.
type SourceDoc struct {
	ID      string            // Unique document ID (e.g., message timestamp, issue ID)
	Content string            // Raw text content
	Meta    map[string]string // Metadata: source_uri, title, channel, author, etc.
}

// SourceChunker creates model.Chunks from source documents.
// Each source (Slack, Linear, Notion) implements this with source-specific logic.
type SourceChunker interface {
	// Chunk converts source documents into model.Chunks for VDB insertion.
	// Chunks do NOT have embeddings — the caller is responsible for embedding.
	Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error)
}

// SlackChunker chunks Slack messages, grouping thread replies together.
type SlackChunker struct {
	Chunker *Chunker
}

// NewSlackChunker creates a SlackChunker with default chunking params.
func NewSlackChunker() *SlackChunker {
	return &SlackChunker{
		Chunker: NewChunker(800, 100),
	}
}

func (sc *SlackChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
	var chunks []model.Chunk
	now := time.Now().Unix()

	for _, doc := range docs {
		text := strings.TrimSpace(doc.Content)
		if text == "" {
			continue
		}

		// Prepend metadata context
		var sb strings.Builder
		if ch, ok := doc.Meta["channel"]; ok {
			sb.WriteString(fmt.Sprintf("[채널: %s", ch))
			if author, ok := doc.Meta["author"]; ok {
				sb.WriteString(fmt.Sprintf(", 작성자: %s", author))
			}
			sb.WriteString("] ")
		}
		sb.WriteString(text)

		content := sb.String()
		parts := sc.Chunker.Split(content)

		for i, part := range parts {
			chunkID := fmt.Sprintf("%s-chunk-%d", doc.ID, i)
			sourceURI := doc.Meta["source_uri"]
			if sourceURI == "" {
				sourceURI = doc.ID
			}

			chunk := model.Chunk{
				ChunkID:      chunkID,
				SourceNodeID: doc.ID,
				Source:       source,
				SourceURI:     sourceURI,
				Content:      part,
				CreatedAt:    now,
				DocID:        doc.ID,
				ChunkIndex:   i,
			}
			chunks = append(chunks, chunk)
		}
	}

	return chunks, nil
}

// LinearChunker chunks Linear issues (description + comments combined).
type LinearChunker struct {
	Chunker *Chunker
}

// NewLinearChunker creates a LinearChunker.
func NewLinearChunker() *LinearChunker {
	return &LinearChunker{
		Chunker: NewChunker(1000, 100),
	}
}

func (lc *LinearChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
	var chunks []model.Chunk
	now := time.Now().Unix()

	for _, doc := range docs {
		text := strings.TrimSpace(doc.Content)
		if text == "" {
			continue
		}

		// Prepend issue context
		var sb strings.Builder
		if title, ok := doc.Meta["title"]; ok {
			sb.WriteString(fmt.Sprintf("[%s] ", title))
		}
		if state, ok := doc.Meta["state"]; ok {
			sb.WriteString(fmt.Sprintf("(상태: %s) ", state))
		}
		sb.WriteString(text)

		content := sb.String()
		parts := lc.Chunker.Split(content)

		for i, part := range parts {
			chunkID := fmt.Sprintf("%s-chunk-%d", doc.ID, i)
			sourceURI := doc.Meta["source_uri"]

			chunk := model.Chunk{
				ChunkID:      chunkID,
				SourceNodeID: doc.ID,
				Source:       source,
				SourceURI:     sourceURI,
				Content:      part,
				CreatedAt:    now,
				DocID:        doc.ID,
				ChunkIndex:   i,
			}
			chunks = append(chunks, chunk)
		}
	}

	return chunks, nil
}

// NotionChunker chunks Notion pages (properties + body combined).
type NotionChunker struct {
	Chunker *Chunker
}

// NewNotionChunker creates a NotionChunker with markdown-aware chunking.
func NewNotionChunker() *NotionChunker {
	return &NotionChunker{
		Chunker: NewChunker(1200, 100),
	}
}

func (nc *NotionChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
	var chunks []model.Chunk
	now := time.Now().Unix()

	for _, doc := range docs {
		text := strings.TrimSpace(doc.Content)
		if text == "" {
			continue
		}

		// Notion content may be markdown — use markdown-aware chunking
		var parts []string
		if containsMarkdownHeadings(text) {
			parts = SplitMarkdown(nc.Chunker, text)
		} else {
			parts = nc.Chunker.Split(text)
		}

		for i, part := range parts {
			chunkID := fmt.Sprintf("%s-chunk-%d", doc.ID, i)
			sourceURI := doc.Meta["source_uri"]

			chunk := model.Chunk{
				ChunkID:      chunkID,
				SourceNodeID: doc.ID,
				Source:       source,
				SourceURI:     sourceURI,
				Content:      part,
				CreatedAt:    now,
				DocID:        doc.ID,
				ChunkIndex:   i,
			}
			chunks = append(chunks, chunk)
		}
	}

	return chunks, nil
}

// containsMarkdownHeadings checks if the text has markdown headings.
func containsMarkdownHeadings(text string) bool {
	return strings.Contains(text, "\n#") ||
		strings.HasPrefix(text, "#")
}
