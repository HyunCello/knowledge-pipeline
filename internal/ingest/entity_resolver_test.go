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

func TestBuildSlackResolver(t *testing.T) {
	users := []SlackUser{
		{
			ID:          "U081FQT6ZB5",
			Name:        "yuhyunkim",
			RealName:    "김유현",
			DisplayName: "yuhyun",
			IsBot:       false,
			Deleted:     false,
		},
		{
			ID:          "U081ML81CB0",
			Name:        "notion",
			RealName:    "Notion",
			DisplayName: "Notion",
			IsBot:       true,
			Deleted:     false,
		},
		{
			ID:       "UOLD",
			Name:     "olduser",
			RealName: "삭제된사용자",
			IsBot:    false,
			Deleted:  true,
		},
	}
	channels := []SlackChannel{
		{ID: "C081ADCV8FQ", Name: "03_team-nav"},
	}

	r := BuildSlackResolver(users, channels)

	// Deleted user SHOULD be registered (with fallback names) so historical mentions resolve
	if _, found := r.Resolve("삭제된사용자"); !found {
		t.Error("deleted user with real_name should be in resolver")
	}
	if _, found := r.Resolve("olduser"); !found {
		t.Error("deleted user name alias should be in resolver")
	}

	// Active user: all aliases should resolve to same canonical ID
	canonical, found := r.Resolve("김유현")
	if !found {
		t.Fatal("김유현 not found in resolver")
	}

	// All aliases should resolve to the same canonical ID
	aliases := []string{"김유현", "yuhyunkim", "yuhyun", "U081FQT6ZB5"}
	for _, alias := range aliases {
		got, ok := r.Resolve(alias)
		if !ok {
			t.Errorf("alias %q not found in resolver", alias)
			}
		if got != canonical {
			t.Errorf("alias %q resolved to %q, want %q", alias, got, canonical)
		}
	}

	// Bot should have type override to artifact
	newType, overridden := r.ResolveType("Notion", "person")
	if !overridden {
		t.Error("bot Notion should have type override")
	}
	if newType != "artifact" {
		t.Errorf("bot Notion type = %q, want artifact", newType)
	}

	// Channel name should resolve
	chCanonical, chFound := r.Resolve("03_team-nav")
	if !chFound {
		t.Error("channel 03_team-nav not found in resolver")
	}
	if chCanonical == canonical {
		t.Error("channel canonical ID should differ from user canonical ID")
	}
}

func TestEntityResolver_KnownBotPackages(t *testing.T) {
	r := NewEntityResolver()
	r.RegisterKnownBotPackages()

	botPackages := []string{"alice4_main", "alice5", "heroehs_state_estimator", "alice_simulation"}
	for _, pkg := range botPackages {
		newType, overridden := r.ResolveType(pkg, "person")
		if !overridden {
			t.Errorf("known bot package %q should have type override", pkg)
		}
		if newType != "artifact" {
			t.Errorf("bot package %q type = %q, want artifact", pkg, newType)
		}
	}
}
