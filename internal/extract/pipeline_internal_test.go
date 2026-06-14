package extract

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// --- PipelineExtractor integration tests ---

func TestPipelineExtractor_MockAllTiers(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.9, "start": 0, "end": 3},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "박시형", "tag": "NNP"},
				{"form": "로봇", "tag": "NNG"},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	defer glinerServer.Close()
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline failed: %v", err)
	}

	if result.Method != "pipeline" {
		t.Errorf("method should be pipeline, got %s", result.Method)
	}

	foundPark := false
	for _, e := range result.Entities {
		if e.Name == "박시형" {
			foundPark = true
			if e.Tier != 1 {
				t.Errorf("박시형 should be tier1 (GLiNER), got tier%d", e.Tier)
			}
		}
	}
	if !foundPark {
		t.Error("박시형 not found in pipeline result")
	}
}

func TestPipelineExtractor_GlinerDown(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte("internal error"))
	}))

	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "박시형", "tag": "NNP"},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	defer glinerServer.Close()
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("박시형")
	if err != nil {
		t.Fatalf("pipeline should not fail when tier1 is down: %v", err)
	}

	if result.Count == 0 {
		t.Error("expected at least tier2 results when tier1 is down")
	}

	for _, e := range result.Entities {
		if e.Tier < 2 {
			t.Errorf("expected tier >= 2 when gliner is down, got tier%d for %s", e.Tier, e.Name)
		}
	}
}

func TestPipelineExtractor_KiwiDown(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.9, "start": 0, "end": 3},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		w.Write([]byte("overloaded"))
	}))

	defer glinerServer.Close()
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline should not fail when tier2 is down: %v", err)
	}

	foundGliner := false
	for _, e := range result.Entities {
		if e.Source == "gliner" {
			foundGliner = true
		}
	}
	if !foundGliner {
		t.Error("expected GLiNER results even when Kiwi is down")
	}
}

func TestPipelineExtractor_BothServersDown(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))

	defer glinerServer.Close()
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline should not fail when both servers are down: %v", err)
	}

	if result.Count > 0 {
		for _, e := range result.Entities {
			if e.Tier < 3 {
				t.Errorf("expected tier >= 3 when both servers down, got tier%d for %s", e.Tier, e.Name)
			}
		}
	}
}

func TestPipelineExtractor_EmptyInput(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:9999", "http://localhost:9998", false)
	result, err := pe.Extract("")
	if err != nil {
		t.Fatalf("empty input should not error: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("empty input should produce 0 entities, got %d", result.Count)
	}
	if result.Method != "pipeline" {
		t.Errorf("method should still be pipeline, got %q", result.Method)
	}
}

func TestPipelineStats(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:9999", "http://localhost:9998", false)
	stats := pe.PipelineStats()
	if stats == "" {
		t.Error("PipelineStats should return non-empty string")
	}
}

func TestPipeline_LearnFromGliner_Empty(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:9999", "http://localhost:9998", false)
	pe.learnFromGliner(nil)
	pe.learnFromGliner([]Entity{})
}

// --- mergeTiers unit tests ---

func TestMergeTiers_Basic(t *testing.T) {
	tier1 := []Entity{
		{Name: "AeiROBOT", Type: "organization", Source: "gliner", Confidence: 0.83, Tier: 1},
		{Name: "HERoEHS", Type: "organization", Source: "gliner", Confidence: 0.54, Tier: 1},
	}
	tier2 := []Entity{
		{Name: "박시형", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2},
		{Name: "AeiROBOT", Type: "proper_noun", Source: "kiwi", Confidence: 0.4, Tier: 2},
	}
	tier3 := []Entity{
		{Name: "박시형", Type: "proper_noun", Source: "mecab", Confidence: 0.4, Tier: 3},
		{Name: "리팩토링", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
	}

	merged := mergeTiers(tier1, tier2, tier3)
	if len(merged) != 4 {
		t.Fatalf("expected 4 entities, got %d: %v", len(merged), merged)
	}

	if merged[0].Name != "AeiROBOT" || merged[0].Tier != 1 {
		t.Errorf("first entity should be AeiROBOT(tier1), got %v", merged[0])
	}
}

func TestMergeTiers_AliasDedup(t *testing.T) {
	// AROBOT (tier1) and AeiROBOT (tier2) are the same entity via alias
	tier1 := []Entity{{Name: "AROBOT", Type: "organization", Source: "gliner", Confidence: 0.9, Tier: 1}}
	tier2 := []Entity{{Name: "AeiROBOT", Type: "organization", Source: "kiwi", Confidence: 0.7, Tier: 2}}

	merged := mergeTiers(tier1, tier2, nil)
	if len(merged) != 1 {
		t.Fatalf("expected 1 entity after alias dedup, got %d: %v", len(merged), merged)
	}
	if merged[0].Name != "AeiROBOT" {
		t.Errorf("merged name should be AeiROBOT (canonical), got %q", merged[0].Name)
	}
	if merged[0].Tier != 1 {
		t.Errorf("tier1 should win, got tier%d", merged[0].Tier)
	}
}

func TestMergeTiers_EmptyTiers(t *testing.T) {
	merged := mergeTiers(nil, nil, nil)
	if len(merged) != 0 {
		t.Errorf("empty input should produce empty output, got %d", len(merged))
	}

	tier3 := []Entity{
		{Name: "로봇", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
	}
	merged = mergeTiers(nil, nil, tier3)
	if len(merged) != 1 || merged[0].Name != "로봇" {
		t.Errorf("tier3-only should work, got %v", merged)
	}
}

func TestMergeTiers_DuplicateResolution(t *testing.T) {
	tier1 := []Entity{{Name: "X", Type: "person", Source: "gliner", Confidence: 0.9, Tier: 1}}
	tier2 := []Entity{{Name: "X", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2}}

	merged := mergeTiers(tier1, tier2, nil)
	if len(merged) != 1 {
		t.Fatalf("expected 1 entity after dedup, got %d", len(merged))
	}
	if merged[0].Tier != 1 {
		t.Errorf("tier1 should win, got tier%d", merged[0].Tier)
	}
}

func TestMergeTiers_Tier2Only(t *testing.T) {
	tier2 := []Entity{
		{Name: "김유현", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2},
		{Name: "SW2팀", Type: "proper_noun", Source: "kiwi", Confidence: 0.5, Tier: 2},
	}
	merged := mergeTiers(nil, tier2, nil)
	if len(merged) != 2 {
		t.Fatalf("expected 2 entities from tier2-only, got %d", len(merged))
	}
	for _, e := range merged {
		if e.Tier != 2 {
			t.Errorf("all entities should be tier2, got tier%d for %s", e.Tier, e.Name)
		}
	}
}

func TestMergeTiers_AllTiersSameName(t *testing.T) {
	tier1 := []Entity{{Name: "박시형", Type: "person", Source: "gliner", Confidence: 0.92, Tier: 1}}
	tier2 := []Entity{{Name: "박시형", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2}}
	tier3 := []Entity{{Name: "박시형", Type: "proper_noun", Source: "mecab", Confidence: 0.4, Tier: 3}}

	merged := mergeTiers(tier1, tier2, tier3)
	if len(merged) != 1 {
		t.Fatalf("expected 1 entity (all same name), got %d: %v", len(merged), merged)
	}
	if merged[0].Tier != 1 {
		t.Errorf("tier1 should win for all-same-name, got tier%d", merged[0].Tier)
	}
}

func TestMergeTiers_NormalizedNameDedup(t *testing.T) {
	tier1 := []Entity{{Name: "김유현", Type: "person", Source: "gliner", Confidence: 0.9, Tier: 1}}
	tier2 := []Entity{{Name: "김유현은", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2}}

	merged := mergeTiers(tier1, tier2, nil)
	if len(merged) != 1 {
		t.Fatalf("expected 1 entity after korean particle dedup, got %d: %v", len(merged), merged)
	}
	if merged[0].Tier != 1 {
		t.Errorf("tier1 should win, got tier%d", merged[0].Tier)
	}
	if merged[0].Name != "김유현" {
		t.Errorf("name should be normalized to 김유현, got %q", merged[0].Name)
	}
}

// --- normalizeKorean comprehensive tests ---

func TestNormalizeKorean(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		// Basic particle stripping
		{"김유현은", "김유현"},
		{"SW2팀은", "SW2팀"},
		{"로봇이", "로봇"},
		{"AROBOT", "AeiROBOT"},  // alias normalization
		{"AeiROBOT", "AeiROBOT"},
		{"박시형", "박시형"},
		{"도현구와", "도현구"},
		{"비전을", "비전"},
		{"리팩토링에서", "리팩토링"},
		{"승환처럼", "승환"},

		// Compound particles — iterative stripping
		{"도현구로부터", "도현구"},  // 로 + 부터 → 도현구
		{"서울으로", "서울"},       // 으로 stripped

		// Compound particles
		{"것이라고", "것"},       // 이라고 stripped
		{"이것만", "이것"},       // 만 stripped
		{"우리조차", "우리"},     // 조차 stripped
		{"너마저", "너"},         // 마저 stripped

		// No stripping for non-particle suffix
		{"로봇축구", "로봇축구"},
		{"개발자", "개발자"},

		// Edge: particle is the whole string (len check: s must be longer than particle)
		{"은", "은"},
		{"이", "이"},

		// Mixed script
		{"v0.1.0", "v0.1.0"},
		{"ROS를", "ROS"},

		// Short names + particle
		{"이가", "이"},
		{"박은", "박"},
		{"최만", "최"},

		// Alias normalization
		{"arobot", "AeiROBOT"},
		{"HERoEHS", "HERoEHS"},
		{"heroehs", "HERoEHS"},
	}

	for _, tt := range tests {
		got := normalizeKorean(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeKorean(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

// --- normalizeAliases unit tests ---

func TestNormalizeAliases(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		// Company name variants → canonical
		{"AROBOT", "AeiROBOT"},
		{"arobot", "AeiROBOT"},
		{"AeiROBOT", "AeiROBOT"},
		{"aeirobot", "AeiROBOT"},
		{"Aei Robot", "AeiROBOT"},
		{"HERoEHS", "HERoEHS"},
		{"heroehs", "HERoEHS"},
		{"AROBOT&HERoEHS", "AeiROBOT&HERoEHS"},
		// Non-alias: pass through unchanged
		{"박시형", "박시형"},
		{"로봇", "로봇"},
		{"김유현", "김유현"},
		{"v0.1.0", "v0.1.0"},
	}
	for _, tt := range tests {
		got := normalizeAliases(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeAliases(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestNormalizeKorean_WithAliasIntegration(t *testing.T) {
	// AROBOT with particle → should strip particle first, then alias
	got := normalizeKorean("AROBOT은")
	if got != "AeiROBOT" {
		t.Errorf("normalizeKorean(`AROBOT은`) = %q, want %q (particle strip + alias)", got, "AeiROBOT")
	}

	got = normalizeKorean("arobot은")
	if got != "AeiROBOT" {
		t.Errorf("normalizeKorean(`arobot은`) = %q, want %q", got, "AeiROBOT")
	}

	// AeiROBOT without particle → alias only (already canonical)
	got = normalizeKorean("AeiROBOT")
	if got != "AeiROBOT" {
		t.Errorf("normalizeKorean(`AeiROBOT`) = %q, want %q", got, "AeiROBOT")
	}

	// mergeTiers: AROBOT from tier1 + AeiROBOT from tier2 → should dedup to 1 entity
	tier1 := []Entity{{Name: "AROBOT", Type: "organization", Source: "gliner", Confidence: 0.9, Tier: 1}}
	tier2 := []Entity{{Name: "AeiROBOT", Type: "organization", Source: "kiwi", Confidence: 0.7, Tier: 2}}
	merged := mergeTiers(tier1, tier2, nil)
	if len(merged) != 1 {
		t.Fatalf("expected 1 entity after alias dedup, got %d: %v", len(merged), merged)
	}
	if merged[0].Name != "AeiROBOT" {
		t.Errorf("merged name should be AeiROBOT (canonical), got %q", merged[0].Name)
	}
	if merged[0].Tier != 1 {
		t.Errorf("tier1 should win, got tier%d", merged[0].Tier)
	}
}

// --- mecabConfidence unit tests ---

func TestMeCabConfidence(t *testing.T) {
	tests := []struct {
		entityType string
		expected   float64
	}{
		{"proper_noun", 0.4},
		{"common_noun", 0.25},
		{"person", 0.4},
		{"location", 0.35},
		{"organization", 0.35},
		{"noun", 0.2},
		{"unknown_type", 0.2},
		{"", 0.2},
	}
	for _, tt := range tests {
		got := mecabConfidence(tt.entityType)
		if got != tt.expected {
			t.Errorf("mecabConfidence(%q) = %f, want %f", tt.entityType, got, tt.expected)
		}
	}
}

// --- isNounTag unit tests ---

func TestIsNounTag(t *testing.T) {
	tests := []struct {
		feature  string
		expected bool
	}{
		{"NNG,*,T,로봇,*,*,*,*", true},
		{"NNP,인명,T,박시형,*,*,*,*", true},
		{"SL,*,F,robot,*,*,*,*", true},
		{"JX,*,T,은,*,*,*,*", false},
		{"VV,*,F,하다,*,*,*,*", false},
		{"NNP", true},
		{"NNG", true},
		{"SL", true},
		{"Noun", false},      // Kiwi tag — not in whitelist
		{"명사,일반", false},   // Kiwi tag — not in whitelist
		{"", false},
	}
	for _, tt := range tests {
		got := isNounTag(tt.feature)
		if got != tt.expected {
			t.Errorf("isNounTag(%q) = %v, want %v", tt.feature, got, tt.expected)
		}
	}
}

// --- nounType unit tests ---

func TestNounType(t *testing.T) {
	tests := []struct {
		feature  string
		expected string
	}{
		{"NNP,인명,T,박시형,*,*,*,*", "person"},
		{"NNP,지명,T,서울,*,*,*,*", "location"},
		{"NNP,조직,T,AROBOT,*,*,*,*", "organization"},
		{"NNP,*,T,로봇,*,*,*,*", "proper_noun"},
		{"NNG,*,T,로봇,*,*,*,*", "common_noun"},
		{"VV,*,F,하다,*,*,*,*", "noun"},
	}
	for _, tt := range tests {
		got := nounType(tt.feature)
		if got != tt.expected {
			t.Errorf("nounType(%q) = %q, want %q", tt.feature, got, tt.expected)
		}
	}
}

func TestMergeTiers_SubsumeFilter(t *testing.T) {
	// Tier2 "에이로봇" should subsume tier3 "에이"
	// Tier2 "플랫폼" should subsume tier3 "플랫"
	tier2 := []Entity{
		{Name: "에이로봇", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2},
		{Name: "플랫폼", Type: "common_noun", Source: "kiwi", Confidence: 0.5, Tier: 2},
	}
	tier3 := []Entity{
		{Name: "에이", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
		{Name: "플랫", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
		{Name: "로보컵", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
	}

	merged := mergeTiers(nil, tier2, tier3)

	// "에이" and "플랫" should be filtered out (subsumed)
	// "로보컵" should survive (not a substring of any tier2 entity)
	names := make(map[string]bool)
	for _, e := range merged {
		names[e.Name] = true
	}

	if names["에이"] {
		t.Error("expected '에이' to be subsumed by '에이로봇'")
	}
	if names["플랫"] {
		t.Error("expected '플랫' to be subsumed by '플랫폼'")
	}
	if !names["로보컵"] {
		t.Error("expected '로보컵' to survive (not subsumed)")
	}
	if len(merged) != 3 {
		t.Errorf("expected 3 entities, got %d: %v", len(merged), merged)
	}
}
