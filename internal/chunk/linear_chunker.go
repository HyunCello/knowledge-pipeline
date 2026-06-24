package chunk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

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
