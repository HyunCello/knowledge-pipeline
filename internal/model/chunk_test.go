package model

import "testing"

func TestChunkFields(t *testing.T) {
	c := Chunk{
		ChunkID:      "chunk-1",
		SourceNodeID: "node-1",
		Source:       "obsidian",
		Content:     "This is a test chunk of text.",
		Embedding:   []float32{0.1, 0.2, 0.3},
		CreatedAt:   1700000000,
		DocID:       "doc-1",
		ChunkIndex:  0,
	}

	if c.ChunkID != "chunk-1" {
		t.Errorf("ChunkID = %q, want %q", c.ChunkID, "chunk-1")
	}
	if c.Source != "obsidian" {
		t.Errorf("Source = %q, want %q", c.Source, "obsidian")
	}
	if c.Content == "" {
		t.Error("Content should not be empty")
	}
	if len(c.Embedding) != 3 {
		t.Errorf("len(Embedding) = %d, want 3", len(c.Embedding))
	}
	if c.ChunkIndex != 0 {
		t.Errorf("ChunkIndex = %d, want 0", c.ChunkIndex)
	}
}

func TestChunkZeroValue(t *testing.T) {
	var c Chunk
	if c.ChunkID != "" {
		t.Errorf("zero-value Chunk should have empty ChunkID, got %q", c.ChunkID)
	}
	if c.CreatedAt != 0 {
		t.Errorf("zero-value Chunk should have zero CreatedAt, got %d", c.CreatedAt)
	}
}
