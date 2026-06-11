package reindex

import (
	"strings"
	"unicode/utf8"
)

// Chunker splits text into overlapping chunks that respect sentence boundaries.
type Chunker struct {
	MaxSize  int // Maximum chunk size in characters
	Overlap  int // Overlap size in characters
}

// NewChunker creates a Chunker with the given max size and overlap.
func NewChunker(maxSize, overlap int) *Chunker {
	return &Chunker{MaxSize: maxSize, Overlap: overlap}
}

// Split breaks text into chunks. It tries to split at sentence boundaries
// (period, question mark, exclamation mark followed by whitespace or end of text).
// Each chunk respects MaxSize; overlap is applied between consecutive chunks.
func (c *Chunker) Split(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	// If text fits in one chunk, return as-is
	if utf8.RuneCountInString(text) <= c.MaxSize {
		return []string{text}
	}

	var chunks []string
	start := 0
	runes := []rune(text)

	for start < len(runes) {
		end := start + c.MaxSize
		if end >= len(runes) {
			// Last chunk — take the rest
			chunk := strings.TrimSpace(string(runes[start:]))
			if chunk != "" {
				chunks = append(chunks, chunk)
			}
			break
		}

		// Look for a sentence boundary within the last portion of the chunk
		// Search backwards from end for a sentence boundary
		splitAt := findSentenceBoundary(runes, start, end)
		if splitAt <= start {
			// No boundary found; hard-split at end
			splitAt = end
		}

		chunk := strings.TrimSpace(string(runes[start:splitAt]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}

		// Move start back by overlap, but at least advance by 1
		nextStart := splitAt - c.Overlap
		if nextStart <= start {
			nextStart = splitAt
		}
		start = nextStart
	}

	return chunks
}

// findSentenceBoundary finds the best split point between start and end,
// preferring sentence boundaries (period/question/exclamation + whitespace).
func findSentenceBoundary(runes []rune, start, end int) int {
	// Search backwards from end for sentence boundary
	// Only look in the last 25% of the chunk to avoid too-small chunks
	searchStart := start + (end-start)*3/4
	if searchStart < start {
		searchStart = start
	}

	bestSplit := end

	for i := end - 1; i >= searchStart; i-- {
		if isSentenceBoundary(runes, i) {
			// Split after the whitespace that follows the punctuation
			splitAt := i + 1
			// Skip any whitespace after the boundary
			for splitAt < end && isWhitespace(runes[splitAt]) {
				splitAt++
			}
			if splitAt > start {
				return splitAt
			}
		}
	}

	// If no sentence boundary found, try newline
	for i := end - 1; i >= searchStart; i-- {
		if runes[i] == '\n' {
			splitAt := i + 1
			if splitAt > start {
				return splitAt
			}
		}
	}

	return bestSplit
}

// isSentenceBoundary checks if position i is a sentence boundary
// (sentence-ending punctuation followed by whitespace or end of text).
func isSentenceBoundary(runes []rune, i int) bool {
	r := runes[i]
	if r != '.' && r != '?' && r != '!' && r != '다' && r != '요' {
		return false
	}
	// Next character must be whitespace or end of text
	if i+1 >= len(runes) {
		return true
	}
	return isWhitespace(runes[i+1])
}

func isWhitespace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}
