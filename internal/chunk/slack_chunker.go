package chunk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// SlackChunker chunks Slack messages using time-based parent windows.
// Messages in the same channel within a 5-minute gap are grouped into a parent window,
// which becomes a single chunk for embedding. Windows exceeding ParentWindowMaxChars
// are split using the base Chunker to respect sentence boundaries.
type SlackChunker struct {
	Chunker *Chunker
}

// NewSlackChunker creates a SlackChunker with parent window + fallback chunking.
func NewSlackChunker() *SlackChunker {
	return &SlackChunker{
		Chunker: NewChunker(1200, 100),
	}
}

func (sc *SlackChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
	if len(docs) == 0 {
		return nil, nil
	}

	// Group docs by channel for parent window building
	channelDocs := groupByChannel(docs)

	var chunks []model.Chunk
	now := time.Now().Unix()

	for _, docs := range channelDocs {
		// Sort by timestamp within each channel
		sortDocsByTimestamp(docs)

		// Build parent windows
		windows := buildParentWindows(docs)
		for _, win := range windows {
			// Build combined text for the parent window
			var sb strings.Builder
			if ch, ok := win.docs[0].Meta["channel"]; ok {
				sb.WriteString(fmt.Sprintf("[채널: %s", ch))
				if author, ok := win.docs[0].Meta["author"]; ok {
					sb.WriteString(fmt.Sprintf(", 작성자: %s", author))
				}
				sb.WriteString("] ")
			}
			for i, doc := range win.docs {
				if i > 0 {
					sb.WriteString("\n")
				}
				if author, ok := doc.Meta["author"]; ok && author != "" {
					sb.WriteString(fmt.Sprintf("[%s] %s", author, doc.Content))
				} else {
					sb.WriteString(doc.Content)
				}
			}

			content := sb.String()
			parts := sc.Chunker.Split(content)

			// Use first doc's ID as the parent window ID, with window index
			windowID := fmt.Sprintf("%s-window-%d", win.docs[0].ID, win.index)
			ch := win.docs[0].Meta["channel"]
			for i, part := range parts {
				chunkID := fmt.Sprintf("%s-chunk-%d", windowID, i)
				sourceURI := win.docs[0].Meta["source_uri"]
				if sourceURI == "" {
					sourceURI = windowID
				}
				chunk := model.Chunk{
					ChunkID:      chunkID,
					SourceNodeID: windowID,
					Source:       source,
					SourceURI:    sourceURI,
					Content:      part,
					CreatedAt:    now,
					DocID:        windowID,
					ChunkIndex:   i,
					ChannelName:  ch,
				}
				// Pass valid_from from SourceDoc metadata to chunk
				if vf, ok := win.docs[0].Meta["valid_from"]; ok {
					chunk.ValidFrom = vf
				}
				// Parse references from SourceDoc metadata
				if refsJSON, ok := win.docs[0].Meta["references"]; ok && refsJSON != "" {
					var refs map[string]string
					if err := json.Unmarshal([]byte(refsJSON), &refs); err == nil && len(refs) > 0 {
						chunk.References = refs
					}
				}
				chunks = append(chunks, chunk)
			}
		}
	}

	return chunks, nil
}
