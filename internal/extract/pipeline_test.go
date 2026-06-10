package extract

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// --- Unit tests for PipelineExtractor merge logic ---

func TestMergeTiers_Basic(t *testing.T) {
	tier1 := []Entity{
		{Name: "AROBOT", Type: "organization", Source: "gliner", Confidence: 0.83, Tier: 1},
		{Name: "HERoEHS", Type: "organization", Source: "gliner", Confidence: 0.54, Tier: 1},
	}
	tier2 := []Entity{
		{Name: "박시형", Type: "proper_noun", Source: "kiwi", Confidence: 0.7, Tier: 2},
		{Name: "AROBOT", Type: "proper_noun", Source: "kiwi", Confidence: 0.4, Tier: 2}, // duplicate — should be dropped
	}
	tier3 := []Entity{
		{Name: "박시형", Type: "proper_noun", Source: "mecab", Confidence: 0.4, Tier: 3}, // duplicate — should be dropped
		{Name: "리팩토링", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
	}

	merged := mergeTiers(tier1, tier2, tier3)
	if len(merged) != 4 {
		t.Fatalf("expected 4 entities, got %d: %v", len(merged), merged)
	}

	// Verify tier1 entities come first
	if merged[0].Name != "AROBOT" || merged[0].Tier != 1 {
		t.Errorf("first entity should be AROBOT(tier1), got %v", merged[0])
	}
	if merged[1].Name != "HERoEHS" || merged[1].Tier != 1 {
		t.Errorf("second entity should be HERoEHS(tier1), got %v", merged[1])
	}
	if merged[2].Name != "박시형" || merged[2].Tier != 2 {
		t.Errorf("third entity should be 박시형(tier2), got %v", merged[2])
	}

	// 리팩토링 should also be present (tier3)
	found := false
	for _, e := range merged {
		if e.Name == "리팩토링" {
			found = true
			if e.Tier != 3 {
				t.Errorf("리팩토링 should be tier3, got tier%d", e.Tier)
			}
		}
	}
	if !found {
		t.Error("리팩토링 from tier3 not found in merged result")
	}
}

func TestMergeTiers_EmptyTiers(t *testing.T) {
	merged := mergeTiers(nil, nil, nil)
	if len(merged) != 0 {
		t.Errorf("empty input should produce empty output, got %d", len(merged))
	}

	// Only tier3
	tier3 := []Entity{
		{Name: "로봇", Type: "common_noun", Source: "mecab", Confidence: 0.25, Tier: 3},
	}
	merged = mergeTiers(nil, nil, tier3)
	if len(merged) != 1 || merged[0].Name != "로봇" {
		t.Errorf("tier3-only should work, got %v", merged)
	}
}

func TestMergeTiers_DuplicateResolution(t *testing.T) {
	// Same name in tier1 and tier2 — tier1 wins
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

// --- Integration tests with mock HTTP servers ---

func TestGlinerExtractor_Mock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/predict" {
			t.Errorf("expected /predict, got %s", r.URL.Path)
		}
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.92, "start": 0, "end": 3},
				{"text": "AROBOT", "label": "organization", "score": 0.83, "start": 5, "end": 11},
			},
			"elapsed_ms": 150.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithThreshold(0.5))
	result, err := ext.Extract("박시형은 AROBOT 소속입니다.")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 2 {
		t.Errorf("expected 2 entities, got %d", result.Count)
	}
	if result.Entities[0].Tier != 1 || result.Entities[0].Source != "gliner" {
		t.Errorf("tier1 entity wrong: %v", result.Entities[0])
	}
	if result.Entities[0].Confidence != 0.92 {
		t.Errorf("confidence should be 0.92, got %f", result.Entities[0].Confidence)
	}
}

func TestKiwiExtractor_Mock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tokenize" {
			t.Errorf("expected /tokenize, got %s", r.URL.Path)
		}
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "박시형", "tag": "NNP"},
				{"form": "은", "tag": "JX"},
				{"form": "로봇", "tag": "NNG"},
			},
			"elapsed_ms": 5.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL)
	result, err := ext.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 2 {
		t.Errorf("expected 2 entities (NNP+NNG, JX filtered), got %d: %v", result.Count, result.Entities)
	}
	// NNP should be proper_noun
	if result.Entities[0].Type != "proper_noun" {
		t.Errorf("NNP should map to proper_noun, got %s", result.Entities[0].Type)
	}
	if result.Entities[0].Tier != 2 {
		t.Errorf("tier should be 2, got %d", result.Entities[0].Tier)
	}
}

func TestPipelineExtractor_MockAllTiers(t *testing.T) {
	// Mock GLiNER
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.9, "start": 0, "end": 3},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	// Mock Kiwi
	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "박시형", "tag": "NNP"}, // duplicate — will be dropped
				{"form": "로봇", "tag": "NNG"},   // new — will be added
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))

	defer glinerServer.Close()
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline failed: %v", err)
	}

	// Should have: 박시형(tier1) + 로봇(tier2 or tier3) + MeCab tier3 entities
	fmt.Printf("Pipeline result: %d entities\n", result.Count)
	for _, e := range result.Entities {
		fmt.Printf("  %s (type=%s, tier=%d, conf=%.2f, src=%s)\n", e.Name, e.Type, e.Tier, e.Confidence, e.Source)
	}

	if result.Method != "pipeline" {
		t.Errorf("method should be pipeline, got %s", result.Method)
	}

	// 박시형 must be tier1 (GLiNER)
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
	// GLiNER server returns 500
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

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL)
	result, err := pe.Extract("박시형")
	if err != nil {
		t.Fatalf("pipeline should not fail when tier1 is down: %v", err)
	}

	// Should still get results from tier2
	if result.Count == 0 {
		t.Error("expected at least tier2 results when tier1 is down")
	}

	// All entities should be tier ≥ 2
	for _, e := range result.Entities {
		if e.Tier < 2 {
			t.Errorf("expected tier ≥ 2 when gliner is down, got tier%d for %s", e.Tier, e.Name)
		}
	}
}

func TestPipelineStats(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:9999", "http://localhost:9998")
	stats := pe.PipelineStats()
	if stats == "" {
		t.Error("PipelineStats should return non-empty string")
	}
}

func TestNormalizeKorean(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"김유현은", "김유현"},
		{"SW2팀은", "SW2팀"},
		{"로봇이", "로봇"},
		{"AROBOT", "AROBOT"},  // no particle — unchanged
		{"박시형", "박시형"},    // no particle — unchanged
		{"도현구와", "도현구"},
		{"비전을", "비전"},
		{"리팩토링에서", "리팩토링"},
		{"승환처럼", "승환"},
		{"팀에서부터", "팀"},   // longest match first
	}

	for _, tt := range tests {
		got := normalizeKorean(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeKorean(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}
