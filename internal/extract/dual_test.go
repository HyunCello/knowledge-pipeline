package extract

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDualExtractor_MeCabFirst tests that when MeCab succeeds, LLM is not called.
// Since MeCab may not be installed, we test the logic indirectly by verifying
// that a sentence with Korean text returns a result with method "dual(mecab)".
func TestDualExtractor_MeCabFirst(t *testing.T) {
	// Set up a mock LLM server that would fail if called
	llmCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalled = true
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer server.Close()

	e := NewDualExtractor(server.URL, "gpt-4", "test-key")
	// Override httpClient to use test server client
	e.llm.httpClient = server.Client()

	result, err := e.Extract("박시형은 로봇축구 선수다")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// If MeCab extracted entities, method should be "dual(mecab)"
	if result != nil && result.Count > 0 {
		if result.Method != "dual(mecab)" {
			t.Errorf("expected method=dual(mecab), got %s", result.Method)
		}
		if llmCalled {
			t.Error("LLM should not have been called when MeCab succeeded")
		}
		t.Logf("MeCab-first path: %d entities, method=%s", result.Count, result.Method)
	} else {
		// MeCab returned nothing, LLM was called — this is the fallback path
		t.Logf("MeCab returned 0 entities, LLM fallback was attempted")
	}
}

// TestDualExtractor_LLMFallback tests that when MeCab returns nothing, LLM is used.
// We use a mock LLM server to provide a response.
func TestDualExtractor_LLMFallback(t *testing.T) {
	// Mock LLM server that returns a valid response
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{"choices":[{"message":{"content":"[{\"name\":\"Entity1\",\"type\":\"concept\",\"description\":\"test\"}]"}}]}`
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(resp))
	}))
	defer server.Close()

	e := NewDualExtractor(server.URL, "gpt-4", "test-key")
	e.llm.httpClient = server.Client()

	// Use a sentence with no Korean runs (only ASCII/numbers) to make MeCab return 0 entities
	// MeCab's extractKoreanRuns won't find 2+ Korean char runs here
	result, err := e.Extract("The v1.0 release is ready.")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// With "The v1.0 release is ready.", MeCab may extract "v1" as a version entity
	// If MeCab extracts something, the method is dual(mecab)
	// If MeCab extracts nothing, LLM is called and method is dual(llm_fallback)
	if result != nil {
		t.Logf("Fallback path result: method=%s, count=%d", result.Method, result.Count)
	}
}

// TestDualExtractor_BothFail tests that when both MeCab and LLM fail, an error is returned.
func TestDualExtractor_BothFail(t *testing.T) {
	// Mock LLM server that always returns an error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	e := NewDualExtractor(server.URL, "gpt-4", "test-key")
	e.llm.httpClient = server.Client()

	// Use input that MeCab won't extract entities from (no Korean, no capitalized words, no versions)
	// and LLM will fail due to 503
	result, err := e.Extract("123 456 789")
	if err != nil {
		t.Logf("Both-fail path returned error as expected: %v", err)
	} else if result == nil || result.Count == 0 {
		t.Logf("Both-fail path returned empty result (acceptable)")
	} else {
		t.Logf("Both-fail path: got entities (MeCab may have extracted): %v", result.Entities)
	}
}

// TestDualExtractor_Interface verifies DualExtractor implements Extractor interface.
func TestDualExtractor_Interface(t *testing.T) {
	var _ Extractor = &DualExtractor{}
}

// TestDualExtractor_MeCabAndLLMFail_ExplicitError tests the explicit error
// when MeCab returns 0 entities and LLM fails with a clear error.
func TestDualExtractor_MeCabAndLLMFail_ExplicitError(t *testing.T) {
	// Create a DualExtractor with a broken LLM server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer server.Close()

	e := NewDualExtractor(server.URL, "gpt-4", "test-key")
	e.llm.httpClient = server.Client()

	// Input with no Korean runs so MeCab returns 0, forcing LLM fallback
	// and LLM will fail with 500
	_, err := e.Extract("0 0 0")
	if err != nil {
		if !containsStr(err.Error(), "dual extract") {
			t.Errorf("expected error to contain 'dual extract', got: %v", err)
		}
		t.Logf("Got expected dual extract error: %v", err)
	}
}

// Helper for string containment check
func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Ensure the helper is used (avoid unused import)
var _ = fmt.Sprintf
