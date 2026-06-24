package chunk

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
)

// SourceDoc represents a document to be chunked from an external source.
type SourceDoc struct {
	ID        string            // Unique document ID (e.g., message timestamp, issue ID)
	Content   string            // Raw text content
	Timestamp string            // ISO 8601 or source-native timestamp (e.g., Slack TS "1718400000.000100")
	Meta      map[string]string // Metadata: source_uri, title, channel, author, etc.
}

// SourceChunker creates model.Chunks from source documents.
// Each source (Slack, Linear, Notion) implements this with source-specific logic.
type SourceChunker interface {
	// Chunk converts source documents into model.Chunks for VDB insertion.
	// Chunks do NOT have embeddings — the caller is responsible for embedding.
	Chunk(ctx context.Context, source string, docs []SourceDoc) ([]model.Chunk, error)
}

// Parent window constants (ported from katok pattern).
const (
	ParentWindowSeconds = 300 // 5 minutes — gap larger than this starts a new window
	ParentWindowMaxChars = 3000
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
		Chunker: NewChunker(800, 100),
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
					SourceURI:     sourceURI,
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

// parentWindow holds a group of docs within a time window.
type parentWindow struct {
	docs  []SourceDoc
	index int
}

// groupByChannel groups SourceDocs by their "channel" meta key.
// Docs without a channel key go into a single "default" group.
func groupByChannel(docs []SourceDoc) [][]SourceDoc {
	groups := make(map[string][]SourceDoc)
	var order []string // preserve first-seen order
	for _, doc := range docs {
		ch := doc.Meta["channel"]
		if ch == "" {
			ch = "_default"
		}
		if _, exists := groups[ch]; !exists {
			order = append(order, ch)
		}
		groups[ch] = append(groups[ch], doc)
	}
	var result [][]SourceDoc
	for _, ch := range order {
		result = append(result, groups[ch])
	}
	return result
}

// sortDocsByTimestamp sorts docs in-place by Timestamp ascending.
// Docs without a timestamp are placed at the end, preserving original order.
func sortDocsByTimestamp(docs []SourceDoc) {
	// Stable sort: preserve original order for equal timestamps
	sort.SliceStable(docs, func(i, j int) bool {
		ti, tj := docs[i].Timestamp, docs[j].Timestamp
		if ti == "" {
			return false
		}
		if tj == "" {
			return true
		}
		return ti < tj
	})
}

// buildParentWindows groups sorted docs into parent windows.
// A new window starts when:
//   - the gap between consecutive docs exceeds ParentWindowSeconds
//   - the projected window size would exceed ParentWindowMaxChars
func buildParentWindows(docs []SourceDoc) []parentWindow {
	if len(docs) == 0 {
		return nil
	}

	var windows []parentWindow
	current := parentWindow{docs: []SourceDoc{docs[0]}, index: 0}

	for i := 1; i < len(docs); i++ {
		doc := docs[i]
		shouldSplit := false

		// Check time gap
		if current.docs[len(current.docs)-1].Timestamp != "" && doc.Timestamp != "" {
			prevTime, err1 := parseSlackTS(current.docs[len(current.docs)-1].Timestamp)
			nextTime, err2 := parseSlackTS(doc.Timestamp)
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
			projected += len(d.Content) + 1 // +1 for newline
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

// parseSlackTS parses a Slack timestamp (e.g., "1718400000.000100") into time.Time.
func parseSlackTS(ts string) (time.Time, error) {
	// Slack TS is "unixseconds.microseconds" as a string
	parts := strings.SplitN(ts, ".", 2)
	secs, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	micros := int64(0)
	if len(parts) > 1 {
		// Pad/truncate to 6 digits for microseconds
		microStr := parts[1]
		if len(microStr) > 6 {
			microStr = microStr[:6]
		}
		micros, err = strconv.ParseInt(microStr, 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		// Adjust for truncated digits
		for i := len(parts[1]); i < 6; i++ {
			micros *= 10
		}
	}
	return time.Unix(secs, micros*1000), nil
}

// parseEpochTS parses an epoch seconds string (e.g., "1718400000") into time.Time.
func parseEpochTS(ts string) (time.Time, error) {
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(secs, 0), nil
}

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
