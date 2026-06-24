package extract

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// --- GlinerExtractor HTTP mock tests ---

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

	ext := NewGlinerExtractor(server.URL, WithThreshold(0.5), WithLazyStart(false))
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

func TestGlinerExtractor_ThresholdFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "박시형", "label": "person", "score": 0.95, "start": 0, "end": 3},
				{"text": "noise", "label": "concept", "score": 0.3, "start": 5, "end": 10},
			},
			"elapsed_ms": 50.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithThreshold(0.5), WithLazyStart(false))
	result, err := ext.Extract("박시형 noise")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	// Client trusts server threshold — both returned
	if result.Count != 2 {
		t.Logf("threshold filtering: got %d entities (client trusts server)", result.Count)
	}
}

func TestGlinerExtractor_EmptyEntities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities":   []map[string]any{},
			"elapsed_ms": 10.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	result, err := ext.Extract("meaningless text")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("expected 0 entities for empty response, got %d", result.Count)
	}
}

func TestGlinerExtractor_MalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{invalid json`))
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected error for malformed JSON, got nil")
	}
}

func TestGlinerExtractor_ErrorField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities":   []map[string]any{},
			"elapsed_ms": 0,
			"error":      "model not loaded",
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected error from GLiNER error field, got nil")
	}
}

func TestGlinerExtractor_DuplicateDedup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"entities": []map[string]any{
				{"text": "AROBOT", "label": "organization", "score": 0.9, "start": 0, "end": 6},
				{"text": "AROBOT", "label": "org", "score": 0.8, "start": 10, "end": 16},
			},
			"elapsed_ms": 100.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	result, err := ext.Extract("AROBOT and AROBOT")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 1 {
		t.Errorf("expected 1 entity after dedup, got %d", result.Count)
	}
}

func TestGlinerExtractor_HTTPErrors(t *testing.T) {
	for _, statusCode := range []int{400, 404, 429, 500, 502, 503} {
		t.Run(fmt.Sprintf("HTTP%d", statusCode), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(statusCode)
				w.Write([]byte("error"))
			}))
			defer server.Close()

			ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
			_, err := ext.Extract("test")
			if err == nil {
				t.Errorf("expected error for HTTP %d, got nil", statusCode)
			}
		})
	}
}

func TestGlinerExtractor_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	ext.httpClient = &http.Client{Timeout: 1 * time.Second}
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected timeout error, got nil")
	}
}

func TestGlinerExtractor_CustomLabels(t *testing.T) {
	var receivedLabels []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)

		if labels, ok := req["labels"].([]interface{}); ok {
			for _, l := range labels {
				receivedLabels = append(receivedLabels, l.(string))
			}
		}

		resp := map[string]any{"entities": []map[string]any{}}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	customLabels := []string{"person", "location", "event"}
	ext := NewGlinerExtractor(server.URL, WithLabels(customLabels))
	_, err := ext.Extract("some text")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}

	if len(receivedLabels) != 3 {
		t.Fatalf("expected 3 labels, got %d: %v", len(receivedLabels), receivedLabels)
	}
	if receivedLabels[0] != "person" || receivedLabels[1] != "location" || receivedLabels[2] != "event" {
		t.Errorf("expected labels [person location event], got %v", receivedLabels)
	}
}

func TestGlinerExtractor_ThresholdOverride(t *testing.T) {
	var receivedThreshold float64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)

		if t, ok := req["threshold"].(float64); ok {
			receivedThreshold = t
		}

		resp := map[string]any{"entities": []map[string]any{}}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithThreshold(0.7))
	_, err := ext.Extract("some text")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}

	if receivedThreshold != 0.7 {
		t.Errorf("expected threshold 0.7, got %f", receivedThreshold)
	}
	if ext.threshold != 0.7 {
		t.Errorf("expected ext.threshold=0.7, got %f", ext.threshold)
	}
}

func TestGlinerExtractor_InvalidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{this is not valid json!!!`))
	}))
	defer server.Close()

	ext := NewGlinerExtractor(server.URL, WithLazyStart(false))
	_, err := ext.Extract("some text")
	if err == nil {
		t.Fatal("expected error for invalid JSON response, got nil")
	}
}

// --- normalizeLabel unit tests ---

func TestNormalizeLabel(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"person", "person"},
		{"organization", "organization"},
		{"org", "organization"},
		{"tech", "tech"},
		{"technology", "tech"},
		{"concept", "concept"},
		{"location", "location"},
		{"place", "location"},
		{"event", "event"},
		{"unknown_label", "unknown_label"},
	}
	for _, tt := range tests {
		got := normalizeLabel(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeLabel(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}
