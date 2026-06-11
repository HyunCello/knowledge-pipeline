package reindex

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestEmbedBatchClient_EmbedBatch_Empty(t *testing.T) {
	client := NewEmbedBatchClient("http://localhost", "", "test-model", 1024)
	result, err := client.EmbedBatch(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Fatalf("expected nil result for empty input, got %v", result)
	}
}

func TestEmbedBatchClient_EmbedBatch_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/embeddings" {
			t.Errorf("expected /embeddings, got %s", r.URL.Path)
		}

		var reqBody map[string]any
		json.NewDecoder(r.Body).Decode(&reqBody)

		input, _ := reqBody["input"].([]any)
		model := reqBody["model"].(string)
		if model != "test-model" {
			t.Errorf("expected model test-model, got %s", model)
		}

		data := make([]map[string]any, len(input))
		for i := range input {
			data[i] = map[string]any{
				"embedding": []float32{0.1, 0.2, 0.3},
				"index":     i,
			}
		}

		resp := map[string]any{"data": data}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewEmbedBatchClient(server.URL, "test-api-key", "test-model", 3)
	client.Client = server.Client()

	texts := []string{"hello world", "test text"}
	result, err := client.EmbedBatch(texts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 embeddings, got %d", len(result))
	}
	for i, emb := range result {
		if len(emb) != 3 {
			t.Errorf("embedding %d: expected 3 dims, got %d", i, len(emb))
		}
	}
}

func TestEmbedBatchClient_EmbedBatch_RetryOnRateLimit(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		resp := map[string]any{
			"data": []map[string]any{
				{"embedding": []float32{0.1}, "index": 0},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewEmbedBatchClient(server.URL, "", "test-model", 1)
	client.Client = server.Client()
	client.MaxRetries = 3
	// Override backoff by patching the doEmbed to use a fast backoff for test
	// We use the actual retry loop but with short pauses
	origBackoff := func(attempt int) time.Duration {
		return time.Duration(attempt) * 10 * time.Millisecond
	}
	_ = origBackoff // The actual retry uses attempt*attempt seconds, but for test we accept a small delay

	result, err := client.EmbedBatch([]string{"test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 embedding, got %d", len(result))
	}
	if callCount != 2 {
		t.Fatalf("expected 2 calls (1 rate limit + 1 success), got %d", callCount)
	}
}

func TestEmbedBatchClient_EmbedBatch_APIKey(t *testing.T) {
	var receivedAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		resp := map[string]any{
			"data": []map[string]any{
				{"embedding": []float32{0.1}, "index": 0},
			},
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewEmbedBatchClient(server.URL, "my-secret-key", "test-model", 1)
	client.Client = server.Client()

	_, err := client.EmbedBatch([]string{"test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receivedAuth != "Bearer my-secret-key" {
		t.Errorf("expected 'Bearer my-secret-key', got %q", receivedAuth)
	}
}

func TestEmbedBatchClient_EmbedBatch_MaxRetriesExceeded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal server error"}`))
	}))
	defer server.Close()

	client := NewEmbedBatchClient(server.URL, "", "test-model", 1)
	client.Client = server.Client()
	client.MaxRetries = 0 // Only 1 attempt total (0 retries)
	client.RateLimitPause = 0

	_, err := client.EmbedBatch([]string{"test"})
	if err == nil {
		t.Fatal("expected error after max retries, got nil")
	}
}

func TestEmbedBatchClient_EmbedAll_Batching(t *testing.T) {
	batchSizes := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]any
		json.NewDecoder(r.Body).Decode(&reqBody)
		input := reqBody["input"].([]any)
		batchSizes = append(batchSizes, len(input))

		data := make([]map[string]any, len(input))
		for i := range input {
			data[i] = map[string]any{
				"embedding": []float32{float32(i) * 0.1},
				"index":     i,
			}
		}
		resp := map[string]any{"data": data}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewEmbedBatchClient(server.URL, "", "test-model", 1)
	client.Client = server.Client()
	client.RateLimitPause = 0

	texts := []string{"a", "b", "c", "d", "e"}
	result, err := client.EmbedAll(texts, 2, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 5 {
		t.Fatalf("expected 5 embeddings, got %d", len(result))
	}
	// Should have 3 batches: [2, 2, 1]
	if len(batchSizes) != 3 {
		t.Fatalf("expected 3 batches, got %d: %v", len(batchSizes), batchSizes)
	}
}

func TestIsRateLimitError(t *testing.T) {
	err := &rateLimitError{StatusCode: 429, Body: "too many requests"}
	if !isRateLimitError(err) {
		t.Error("expected isRateLimitError to return true for rateLimitError")
	}
	if isRateLimitError(fmt.Errorf("some other error")) {
		t.Error("expected isRateLimitError to return false for non-rate-limit error")
	}
}
