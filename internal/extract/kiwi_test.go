package extract

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// --- KiwiExtractor HTTP mock tests ---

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

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("박시형은 로봇을 만든다")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 2 {
		t.Errorf("expected 2 entities (NNP+NNG, JX filtered), got %d: %v", result.Count, result.Entities)
	}
	if result.Entities[0].Type != "proper_noun" {
		t.Errorf("NNP should map to proper_noun, got %s", result.Entities[0].Type)
	}
	if result.Entities[0].Tier != 2 {
		t.Errorf("tier should be 2, got %d", result.Entities[0].Tier)
	}
}

func TestKiwiExtractor_ShortTokenFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "은", "tag": "NNP"},
				{"form": "로봇", "tag": "NNG"},
				{"form": "A", "tag": "SL"},
				{"form": "AI", "tag": "SL"},
			},
			"elapsed_ms": 2.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("은 로봇 A AI")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 2 {
		t.Errorf("expected 2 entities (1-char tokens filtered), got %d: %v", result.Count, result.Entities)
	}
}

func TestKiwiExtractor_SLForeignWord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "MeCab", "tag": "SL"},
				{"form": "ROS", "tag": "SL"},
				{"form": "김유현", "tag": "NNP"},
			},
			"elapsed_ms": 3.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("MeCab과 ROS를 김유현이 쓴다")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}

	foundMeCab := false
	foundROS := false
	for _, e := range result.Entities {
		if e.Name == "MeCab" {
			foundMeCab = true
			if e.Type != "foreign_word" {
				t.Errorf("SL should map to foreign_word, got %s", e.Type)
			}
			if e.Confidence != 0.4 {
				t.Errorf("SL confidence should be 0.4, got %f", e.Confidence)
			}
		}
		if e.Name == "ROS" {
			foundROS = true
		}
	}
	if !foundMeCab || !foundROS {
		t.Errorf("expected MeCab and ROS in results, got %v", result.Entities)
	}
}

func TestKiwiExtractor_MalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`broken{json`))
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected error for malformed JSON, got nil")
	}
}

func TestKiwiExtractor_EmptyTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens":     []map[string]any{},
			"elapsed_ms": 1.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("동사만 있어요")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("expected 0 entities for empty tokens, got %d", result.Count)
	}
}

func TestKiwiExtractor_ErrorField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{},
			"error":  "kiwi model not loaded",
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected error from Kiwi error field, got nil")
	}
}

func TestKiwiExtractor_HTTPErrors(t *testing.T) {
	for _, statusCode := range []int{400, 500, 503} {
		t.Run(fmt.Sprintf("HTTP%d", statusCode), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(statusCode)
				w.Write([]byte("error"))
			}))
			defer server.Close()

			ext := NewKiwiExtractor(server.URL, false)
			_, err := ext.Extract("test")
			if err == nil {
				t.Errorf("expected error for HTTP %d, got nil", statusCode)
			}
		})
	}
}

func TestKiwiExtractor_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	ext.httpClient = &http.Client{Timeout: 1 * time.Second}
	_, err := ext.Extract("test")
	if err == nil {
		t.Error("expected timeout error, got nil")
	}
}

func TestKiwiExtractor_DuplicateDedup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"tokens": []map[string]any{
				{"form": "로봇", "tag": "NNG"},
				{"form": "로봇", "tag": "NNG"},
			},
			"elapsed_ms": 1.0,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("로봇 로봇")
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if result.Count != 1 {
		t.Errorf("expected 1 entity after dedup, got %d", result.Count)
	}
}

func TestKiwiExtractor_Down_Tier2(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte("internal server error"))
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	result, err := ext.Extract("박시형은 로봇을 만든다")
	if err == nil {
		t.Fatal("expected error when kiwi server returns 500, got nil")
	}
	if result != nil {
		t.Errorf("expected nil result on 500, got: %v", result)
	}
}

func TestKiwiExtractor_InvalidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{broken json!!!`))
	}))
	defer server.Close()

	ext := NewKiwiExtractor(server.URL, false)
	_, err := ext.Extract("박시형은 로봇을 만든다")
	if err == nil {
		t.Fatal("expected error for invalid JSON response from kiwi, got nil")
	}
}

// --- Kiwi helper unit tests ---

func TestKiwiConfidence(t *testing.T) {
	tests := []struct {
		tag      string
		expected float64
	}{
		{"NNP", 0.7},
		{"NNG", 0.5},
		{"SL", 0.4},
		{"VV", 0.3},
	}
	for _, tt := range tests {
		got := kiwiConfidence(tt.tag)
		if got != tt.expected {
			t.Errorf("kiwiConfidence(%q) = %f, want %f", tt.tag, got, tt.expected)
		}
	}
}

func TestIsKiwiNounTag(t *testing.T) {
	tests := []struct {
		tag      string
		expected bool
	}{
		{"NNP", true},
		{"NNG", true},
		{"SL", true},
		{"VV", false},
		{"JX", false},
		{"EC", false},
		{"MA", false},
		{"", false},
	}
	for _, tt := range tests {
		got := isKiwiNounTag(tt.tag)
		if got != tt.expected {
			t.Errorf("isKiwiNounTag(%q) = %v, want %v", tt.tag, got, tt.expected)
		}
	}
}
