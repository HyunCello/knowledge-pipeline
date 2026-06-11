package extract_test

import (
	"testing"

	"github.com/hyuncello/kg/internal/extract"
)

func TestNewPipelineExtractor(t *testing.T) {
	// Create pipeline extractor with lazy start disabled (no server needed)
	pe := extract.NewPipelineExtractor("", "", false)
	if pe == nil {
		t.Fatal("NewPipelineExtractor returned nil")
	}
}

func TestPipelineExtractorName(t *testing.T) {
	pe := extract.NewPipelineExtractor("", "", false)
	if name := pe.Name(); name != "pipeline" {
		t.Errorf("Name() = %q, want %q", name, "pipeline")
	}
}

func TestExtractEmpty(t *testing.T) {
	pe := extract.NewPipelineExtractor("", "", false)
	result, err := pe.Extract("")
	if err != nil {
		t.Fatalf("Extract(\"\") returned error: %v", err)
	}
	if result.Method != "pipeline" {
		t.Errorf("Method = %q, want %q", result.Method, "pipeline")
	}
	if result.Count != 0 {
		t.Errorf("Count = %d, want 0 for empty input", result.Count)
	}
}

func TestExtractWithNER(t *testing.T) {
	t.Skip("NER server not available")
	pe := extract.NewPipelineExtractor("", "")
	result, err := pe.Extract("테스트 문장입니다")
	if err != nil {
		t.Fatalf("Extract returned error: %v", err)
	}
	if result == nil {
		t.Fatal("Extract returned nil result")
	}
}
