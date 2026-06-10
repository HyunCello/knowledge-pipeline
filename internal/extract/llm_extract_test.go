package extract

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLLMExtractor_Format_ParseExtractResponse(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantLen  int
		wantName string // first entity name if any
	}{
		{
			name:     "plain JSON array",
			input:    `[{"name":"박시형","type":"person","description":"로봇축구 선수"}]`,
			wantLen:  1,
			wantName: "박시형",
		},
		{
			name:     "JSON in markdown code block",
			input:    "```json\n[{\"name\":\"Alice\",\"type\":\"person\",\"description\":\"engineer\"}]\n```",
			wantLen:  1,
			wantName: "Alice",
		},
		{
			name:    "empty array",
			input:   `[]`,
			wantLen: 0,
		},
		{
			name:    "invalid JSON returns empty",
			input:   `not json at all`,
			wantLen: 0,
		},
		{
			name:     "multiple entities",
			input:    `[{"name":"Kim","type":"person","description":"dev"},{"name":"Seoul","type":"org","description":"city"}]`,
			wantLen:  2,
			wantName: "Kim",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entities := parseExtractResponse(tt.input)
			if len(entities) != tt.wantLen {
				t.Fatalf("parseExtractResponse: expected %d entities, got %d", tt.wantLen, len(entities))
			}
			if tt.wantLen > 0 {
				if entities[0].Name != tt.wantName {
					t.Errorf("first entity name: expected %q, got %q", tt.wantName, entities[0].Name)
				}
				if entities[0].Source != "llm" {
					t.Errorf("entity source: expected 'llm', got %q", entities[0].Source)
				}
			}
		})
	}
}

func TestLLMExtractor_Format_BuildExtractPrompt(t *testing.T) {
	prompt := buildExtractPrompt("박시형은 로봇축구 선수다")
	if !strings.Contains(prompt, "박시형은 로봇축구 선수다") {
		t.Errorf("prompt should contain the input text")
	}
	if !strings.Contains(prompt, "JSON") {
		t.Errorf("prompt should mention JSON format")
	}
}

func TestLLMExtractor_NoAPIBase(t *testing.T) {
	e := NewLLMExtractor("", "gpt-4", "key")
	_, err := e.Extract("test")
	if err == nil {
		t.Fatal("expected error when API base is empty")
	}
	if !strings.Contains(err.Error(), "API base not configured") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestLLMExtractor_MockServer(t *testing.T) {
	// Create a mock HTTP server that simulates LLM API
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify request headers
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("expected Authorization header, got %s", r.Header.Get("Authorization"))
		}

		// Read and verify request body
		var reqBody map[string]any
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Errorf("failed to decode request body: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		// Send mock response
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": `[{"name":"박시형","type":"person","description":"로봇축구 선수"}]`,
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	e := NewLLMExtractor(server.URL, "gpt-4", "test-key")
	// Replace httpClient with the test server's client
	e.httpClient = server.Client()

	result, err := e.Extract("박시형은 로봇축구 선수다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Method != "llm" {
		t.Errorf("expected method=llm, got %s", result.Method)
	}
	if result.Count != 1 {
		t.Fatalf("expected 1 entity, got %d", result.Count)
	}
	if result.Entities[0].Name != "박시형" {
		t.Errorf("expected entity name '박시형', got %q", result.Entities[0].Name)
	}
	if result.Entities[0].Source != "llm" {
		t.Errorf("expected source=llm, got %q", result.Entities[0].Source)
	}
}

func TestLLMExtractor_MockServerEmptyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"choices": []map[string]any{},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	e := NewLLMExtractor(server.URL, "gpt-4", "test-key")
	e.httpClient = server.Client()

	result, err := e.Extract("some text")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("expected 0 entities, got %d", result.Count)
	}
}

func TestLLMExtractor_MockServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
	defer server.Close()

	e := NewLLMExtractor(server.URL, "gpt-4", "test-key")
	e.httpClient = server.Client()

	_, err := e.Extract("some text")
	if err == nil {
		t.Fatal("expected error on 500 response")
	}
}
