package chunk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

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
				SourceURI:    sourceURI,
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
