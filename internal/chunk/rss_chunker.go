package chunk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// RSSChunker chunks RSS feed items (title + body combined).
// Each feed item becomes one or more chunks (split by the base Chunker).
type RSSChunker struct {
	Chunker *Chunker
}

// NewRSSChunker creates an RSSChunker.
func NewRSSChunker() *RSSChunker {
	return &RSSChunker{
		Chunker: NewChunker(1000, 100),
	}
}

func (rc *RSSChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
	var chunks []model.Chunk
	now := time.Now().Unix()

	for _, doc := range docs {
		text := strings.TrimSpace(doc.Content)
		if text == "" {
			continue
		}

		// Prepend title context if available
		var sb strings.Builder
		if title, ok := doc.Meta["title"]; ok && title != "" {
			sb.WriteString(fmt.Sprintf("[%s] ", title))
		}
		sb.WriteString(text)

		content := sb.String()
		parts := rc.Chunker.Split(content)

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
