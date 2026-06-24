package chunk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// KakaoChunker chunks KakaoTalk messages using time-based parent windows.
// Same pattern as SlackChunker but uses epoch seconds timestamps.
type KakaoChunker struct {
	Chunker *Chunker
}

// NewKakaoChunker creates a KakaoChunker with parent window + fallback chunking.
func NewKakaoChunker() *KakaoChunker {
	return &KakaoChunker{
		Chunker: NewChunker(800, 100),
	}
}

func (kc *KakaoChunker) Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error) {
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

		// Build parent windows using epoch seconds parser
		windows := buildParentWindowsEpoch(docs)
		for _, win := range windows {
			// Build combined text for the parent window
			var sb strings.Builder
			if ch, ok := win.docs[0].Meta["channel"]; ok {
				sb.WriteString(fmt.Sprintf("[채팅방: %s", ch))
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
			parts := kc.Chunker.Split(content)

			windowID := fmt.Sprintf("%s-window-%d", win.docs[0].ID, win.index)
			sourceURI := win.docs[0].Meta["source_uri"]
			if sourceURI == "" {
				sourceURI = windowID
			}

			for i, part := range parts {
				chunkID := fmt.Sprintf("%s-chunk-%d", windowID, i)
				chunk := model.Chunk{
					ChunkID:      chunkID,
					SourceNodeID: windowID,
					Source:       source,
					SourceURI:    sourceURI,
					Content:      part,
					CreatedAt:    now,
					DocID:        windowID,
					ChunkIndex:   i,
				}
				chunks = append(chunks, chunk)
			}
		}
	}

	return chunks, nil
}

// buildParentWindowsEpoch groups sorted docs into parent windows using epoch seconds timestamps.
func buildParentWindowsEpoch(docs []SourceDoc) []parentWindow {
	if len(docs) == 0 {
		return nil
	}

	var windows []parentWindow
	current := parentWindow{docs: []SourceDoc{docs[0]}, index: 0}

	for i := 1; i < len(docs); i++ {
		doc := docs[i]
		shouldSplit := false

		// Check time gap using epoch seconds parser
		if current.docs[len(current.docs)-1].Timestamp != "" && doc.Timestamp != "" {
			prevTime, err1 := parseEpochTS(current.docs[len(current.docs)-1].Timestamp)
			nextTime, err2 := parseEpochTS(doc.Timestamp)
			if err1 == nil && err2 == nil {
				gap := nextTime.Sub(prevTime).Seconds()
				if gap > float64(ParentWindowSeconds) {
					shouldSplit = true
				}
			}
		}

		// Check projected size
		projected := 0
		for _, d := range current.docs {
			projected += len(d.Content) + 1
		}
		projected += len(doc.Content) + 1
		if projected > ParentWindowMaxChars {
			shouldSplit = true
		}

		if shouldSplit {
			windows = append(windows, current)
			current = parentWindow{docs: []SourceDoc{doc}, index: len(windows)}
		} else {
			current.docs = append(current.docs, doc)
		}
	}
	windows = append(windows, current)

	return windows
}
