package extract

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPipelineExtractor_BothServersUp tests 2-tier merge with both servers responding.
func TestPipelineExtractor_BothServersUp(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"entities": []map[string]any{
				{"text": "김유현", "label": "person", "score": 0.9},
				{"text": "AROBOT", "label": "organization", "score": 0.8},
			},
		})
	}))
	defer glinerServer.Close()

	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"tokens": []map[string]any{
				{"form": "김유현", "tag": "NNP"},
				{"form": "로봇", "tag": "NNG"},
				{"form": "SLAM", "tag": "SL"},
			},
		})
	}))
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("김유현은 AROBOT에서 로봇과 SLAM을 연구한다")
	if err != nil {
		t.Fatalf("pipeline failed: %v", err)
	}

	// GLiNER: 2 entities, Kiwi: 2 new (로봇, SLAM) — 김유현 overlaps
	if result.Count < 3 {
		t.Errorf("expected at least 3 merged entities, got %d", result.Count)
	}

	// Check GLiNER priority — 김유현 should be from gliner
	for _, e := range result.Entities {
		if e.Name == "김유현" && e.Source != "gliner" {
			t.Errorf("김유현 should be from gliner, got source=%s", e.Source)
		}
	}
}

// TestPipelineExtractor_GlinerOnly tests when Kiwi is unavailable.
func TestPipelineExtractor_GlinerOnly(t *testing.T) {
	glinerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.85},
			},
		})
	}))
	defer glinerServer.Close()

	// Kiwi server returns error
	kiwiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer kiwiServer.Close()

	pe := NewPipelineExtractor(glinerServer.URL, kiwiServer.URL, false)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline should not fail when kiwi is down: %v", err)
	}
	if result.Count < 1 {
		t.Errorf("expected at least 1 entity from gliner, got %d", result.Count)
	}
}

// TestPipelineExtractor_BothServersDown tests graceful degradation.
func TestPipelineExtractor_BothServersDown(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:59999", "http://localhost:59998", false)
	result, err := pe.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("pipeline should not fail when both servers are down: %v", err)
	}
	// Should return empty result, not error
	if result == nil {
		t.Fatal("result should not be nil")
	}
}

// TestPipelineExtractor_EmptyInput tests empty text.
func TestPipelineExtractor_EmptyInput(t *testing.T) {
	pe := NewPipelineExtractor("http://localhost:9999", "http://localhost:9998", false)
	result, err := pe.Extract("")
	if err != nil {
		t.Fatalf("empty input should not error: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("empty input should produce 0 entities, got %d", result.Count)
	}
}

// TestPostProcess_StripJosa tests Korean particle removal.
func TestPostProcess_StripJosa(t *testing.T) {
	entities := []Entity{
		{Name: "변우현이", Type: "person", Source: "gliner"},
		{Name: "도현구는", Type: "person", Source: "gliner"},
		{Name: "Isaac-Sim에서", Type: "technology", Source: "gliner"},
		{Name: "A", Type: "other", Source: "kiwi"}, // too short, should be filtered
	}

	result := PostProcess(entities)

	if len(result) != 3 {
		t.Errorf("expected 3 entities after postprocess, got %d", len(result))
	}

	for _, e := range result {
		if e.Name == "변우현이" {
			t.Errorf("josa not stripped: %s", e.Name)
		}
		if e.Name == "도현구는" {
			t.Errorf("josa not stripped: %s", e.Name)
		}
		if e.Name == "Isaac-Sim에서" {
			t.Errorf("josa not stripped: %s", e.Name)
		}
	}
}

// TestStripJosa tests individual josa removal cases.
func TestStripJosa(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"변우현이", "변우현"},
		{"도현구는", "도현구"},
		{"Isaac-Sim에서", "Isaac-Sim"},
		{"Alice4", "Alice4"}, // no josa
		{"김유현", "김유현"},   // no josa
	}

	for _, c := range cases {
		got := stripJosa(c.input)
		if got != c.expected {
			t.Errorf("stripJosa(%q) = %q, want %q", c.input, got, c.expected)
		}
	}
}
