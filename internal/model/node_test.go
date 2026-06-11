package model

import "testing"

func TestNodeFields(t *testing.T) {
	n := Node{
		NodeID:      "test-node-1",
		EntityType:  "person",
		Description: "Test person entity",
		Source:      "test",
		Category:    "named_entity",
		Confidence:  0.95,
		Rank:        "preferred",
		CreatedBy:   "tester",
		SourceURI:   "https://example.com",
		ValidFrom:   "2024-01-01",
		ValidTo:     "2024-12-31",
		Provenance:  `{"source":"test"}`,
		Aliases:     []string{"alias1", "alias2"},
		MergeCount:  0,
	}

	if n.NodeID != "test-node-1" {
		t.Errorf("NodeID = %q, want %q", n.NodeID, "test-node-1")
	}
	if n.EntityType != "person" {
		t.Errorf("EntityType = %q, want %q", n.EntityType, "person")
	}
	if n.Confidence != 0.95 {
		t.Errorf("Confidence = %f, want 0.95", n.Confidence)
	}
	if len(n.Aliases) != 2 {
		t.Errorf("len(Aliases) = %d, want 2", len(n.Aliases))
	}
}

func TestNodeZeroValue(t *testing.T) {
	var n Node
	if n.NodeID != "" {
		t.Errorf("zero-value Node should have empty NodeID, got %q", n.NodeID)
	}
	if n.Confidence != 0 {
		t.Errorf("zero-value Node should have zero Confidence, got %f", n.Confidence)
	}
}
