package chunk

import (
	"context"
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
	ParentWindowSeconds  = 600 // 10 minutes — gap larger than this starts a new window
	ParentWindowMaxChars = 5000
)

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
