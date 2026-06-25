package ingest

import (
	"testing"
)

func TestNormalizeRelation_BasicForms(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		// Form normalization
		{"posted_in", "posted_in"},
		{"posted in", "posted_in"},
		{"posted-in", "posted_in"},
		{"POSTED_IN", "posted_in"},
		{"  posted_in  ", "posted_in"},
		{"posted__in", "posted_in"},

		// Tense normalization
		{"requested", "requests"},
		{"developed", "develops"},
		{"manufactured", "manufactures"},
		{"tested", "tests"},
		{"created", "creates"},

		// Synonym mapping
		{"is_type", "is_type_of"},
		{"is_a", "is_type_of"},
		{"type_of", "is_type_of"},
		{"posted_to", "posted_in"},
		{"posts_in", "posted_in"},
		{"authored", "authored_by"},
		{"is_part_of", "part_of"},
		{"component_of", "part_of"},
		{"used_instead_of", "alternative_to"},
		{"replaced_with", "replaces"},

		// Korean mapping
		{"작성", "authored_by"},
		{"관련", "related_to"},
		{"포함", "includes"},
		{"사용", "uses"},
		{"소속", "belongs_to"},

		// Korean + tense
		{"배치한", "deploys"},
		{"사용하는", "uses"},

		// Structural (should pass through)
		{"authored_by", "authored_by"},
		{"mentions", "mentions"},
		{"replies_to", "replies_to"},

		// Empty
		{"", ""},
	}
	for _, tt := range tests {
		got := NormalizeRelation(tt.input)
		if got != tt.want {
			t.Errorf("NormalizeRelation(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestNormalizeRelation_Dedup(t *testing.T) {
	// All these should normalize to the same thing
	variants := []string{
		"manufactured_by",
		"manufactured by",
		"manufactured-by",
	}
	results := make(map[string]bool)
	for _, v := range variants {
		results[NormalizeRelation(v)] = true
	}
	if len(results) != 1 {
		t.Errorf("Expected 1 unique result, got %d: %v", len(results), results)
	}

	// Purchase request variants
	purchaseVariants := []string{
		"requests_purchase",
		"requested_purchase",
		"requests_purchase_of",
		"requested_purchase_of",
	}
	purchaseResults := make(map[string]bool)
	for _, v := range purchaseVariants {
		purchaseResults[NormalizeRelation(v)] = true
	}
	// Should be 2 unique: requests_purchase and requests_purchase_of
	if len(purchaseResults) > 2 {
		t.Errorf("Expected at most 2 unique purchase results, got %d: %v", len(purchaseResults), purchaseResults)
	}
}
