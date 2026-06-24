package ingest

import (
	"testing"

	"github.com/google/uuid"
)

func TestEntityResolver_BasicAlias(t *testing.T) {
	r := NewEntityResolver()
	canonical := uuid.New().String()
	r.RegisterAlias("김유현", canonical)
	r.RegisterAlias("Kim Yu-hyun", canonical)
	r.RegisterAlias("U081FQT6ZB5", canonical)

	tests := []struct {
		input    string
		expected string
		found    bool
	}{
		{"김유현", canonical, true},
		{"Kim Yu-hyun", canonical, true},
		{"U081FQT6ZB5", canonical, true},
		{"김유현", canonical, true},   // Korean
		{"KIM YU-HYUN", canonical, true}, // Case insensitive
		{"unknown", "unknown", false},
		{"", "", false},
	}

	for _, tt := range tests {
		got, found := r.Resolve(tt.input)
		if found != tt.found {
			t.Errorf("Resolve(%q): found=%v, want %v", tt.input, found, tt.found)
		}
		if tt.found && got != tt.expected {
			t.Errorf("Resolve(%q): got %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestEntityResolver_TypeOverride(t *testing.T) {
	r := NewEntityResolver()
	r.RegisterTypeOverride("alice4_main", "artifact")
	r.RegisterTypeOverride("Alice4", "artifact")

	tests := []struct {
		name      string
		origType  string
		wantType  string
		overridden bool
	}{
		{"alice4_main", "person", "artifact", true},
		{"Alice4", "person", "artifact", true}, // case insensitive
		{"ALICE4_MAIN", "person", "artifact", true},
		{"김유현", "person", "person", false},
	}

	for _, tt := range tests {
		got, ok := r.ResolveType(tt.name, tt.origType)
		if ok != tt.overridden {
			t.Errorf("ResolveType(%q): overridden=%v, want %v", tt.name, ok, tt.overridden)
		}
		if got != tt.wantType {
			t.Errorf("ResolveType(%q): got %q, want %q", tt.name, got, tt.wantType)
		}
	}
}


