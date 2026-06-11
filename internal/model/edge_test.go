package model

import "testing"

func TestEdgeFields(t *testing.T) {
	e := Edge{
		EdgeID:            "edge-1",
		SourceID:          "node-a",
		TargetID:          "node-b",
		Relation:          "related_to",
		Description:       "A is related to B",
		Weight:            1.0,
		Source:            "test",
		Category:          "relation",
		Confidence:        0.9,
		Rank:              "preferred",
		CreatedBy:         "tester",
		SourceURI:         "https://example.com",
		ValidFrom:         "2024-01-01",
		ValidTo:           "2024-12-31",
		Provenance:        `{"source":"test"}`,
		ConflictResolution: "latest_wins",
		Competing:         `[]`,
	}

	if e.EdgeID != "edge-1" {
		t.Errorf("EdgeID = %q, want %q", e.EdgeID, "edge-1")
	}
	if e.SourceID != "node-a" {
		t.Errorf("SourceID = %q, want %q", e.SourceID, "node-a")
	}
	if e.TargetID != "node-b" {
		t.Errorf("TargetID = %q, want %q", e.TargetID, "node-b")
	}
	if e.Relation != "related_to" {
		t.Errorf("Relation = %q, want %q", e.Relation, "related_to")
	}
	if e.Weight != 1.0 {
		t.Errorf("Weight = %f, want 1.0", e.Weight)
	}
}

func TestEdgeZeroValue(t *testing.T) {
	var e Edge
	if e.EdgeID != "" {
		t.Errorf("zero-value Edge should have empty EdgeID, got %q", e.EdgeID)
	}
	if e.Weight != 0 {
		t.Errorf("zero-value Edge should have zero Weight, got %f", e.Weight)
	}
}
