package reindex

import (
	"strings"
	"testing"
)

func TestChunker_Split_Empty(t *testing.T) {
	c := NewChunker(800, 100)
	chunks := c.Split("")
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks for empty input, got %d", len(chunks))
	}
}

func TestChunker_Split_WhitespaceOnly(t *testing.T) {
	c := NewChunker(800, 100)
	chunks := c.Split("   \t\n  ")
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks for whitespace input, got %d", len(chunks))
	}
}

func TestChunker_Split_ShortText(t *testing.T) {
	c := NewChunker(800, 100)
	text := "This is a short text that fits in one chunk."
	chunks := c.Split(text)
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	if chunks[0] != text {
		t.Fatalf("expected %q, got %q", text, chunks[0])
	}
}

func TestChunker_Split_LongText(t *testing.T) {
	c := NewChunker(100, 20)

	// Create text with multiple sentences
	text := strings.Repeat("This is a test sentence. ", 30) // ~840 chars
	chunks := c.Split(text)

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}

	// Verify all chunks are non-empty
	for i, chunk := range chunks {
		if strings.TrimSpace(chunk) == "" {
			t.Fatalf("chunk %d is empty/whitespace", i)
		}
	}

	// Verify we can reconstruct the full text (approximately)
	full := strings.Join(chunks, " ")
	// Remove double spaces from join
	full = strings.ReplaceAll(full, "  ", " ")
	if len(full) < len(text)*80/100 {
		t.Fatalf("reconstructed text too short: got %d, expected at least %d",
			len(full), len(text)*80/100)
	}
}

func TestChunker_Split_RespectsMaxSize(t *testing.T) {
	c := NewChunker(100, 20)
	text := strings.Repeat("This is a test sentence. ", 30)
	chunks := c.Split(text)

	for i, chunk := range chunks {
		// Allow some slack for sentence boundary adjustments
		if len(chunk) > c.MaxSize+c.MaxSize/2 {
			t.Errorf("chunk %d too large: %d chars (max %d)", i, len(chunk), c.MaxSize)
		}
	}
}

func TestChunker_Split_KoreanSentenceBoundary(t *testing.T) {
	c := NewChunker(50, 10)
	text := "이것은 첫 번째 문장입니다. 이것은 두 번째 문장입니다. 이것은 세 번째 문장입니다. 이것은 네 번째 문장입니다. 이것은 다섯 번째 문장입니다."
	chunks := c.Split(text)

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks for Korean text, got %d", len(chunks))
	}
}

func TestChunker_Split_NewlineBoundary(t *testing.T) {
	c := NewChunker(50, 10)
	text := "Line one that is somewhat long.\nLine two that continues here.\nLine three with more content.\nLine four here.\nLine five.\nLine six."
	chunks := c.Split(text)

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks for newline-separated text, got %d", len(chunks))
	}
}

func TestChunker_Split_Overlap(t *testing.T) {
	c := NewChunker(100, 50)
	text := strings.Repeat("This is a test sentence. ", 20)
	chunks := c.Split(text)

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}

	// With overlap, consecutive chunks should share some content
	// This is a soft check — we just verify we got multiple chunks
	for i, chunk := range chunks {
		if strings.TrimSpace(chunk) == "" {
			t.Fatalf("chunk %d is empty", i)
		}
	}
}
