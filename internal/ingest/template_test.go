package ingest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultTemplates_HasAllSources(t *testing.T) {
	r := DefaultTemplates()
	for _, src := range []string{"slack", "linear", "notion", "kakao"} {
		if r.GetTemplate(src) == nil {
			t.Errorf("DefaultTemplates: missing template for source %q", src)
		}
	}
}

func TestDefaultTemplates_SlackConfig(t *testing.T) {
	tmpl := DefaultTemplates().GetTemplate("slack")
	if tmpl == nil {
		t.Fatal("missing slack template")
	}
	if tmpl.ChunkSize != 2000 {
		t.Errorf("slack chunk_size = %d, want 2000", tmpl.ChunkSize)
	}
	if tmpl.ChunkOverlap != 200 {
		t.Errorf("slack chunk_overlap = %d, want 200", tmpl.ChunkOverlap)
	}
	if len(tmpl.Metadata.Fields) != 4 {
		t.Errorf("slack metadata fields = %d, want 4", len(tmpl.Metadata.Fields))
	}
	if len(tmpl.EntityHints) == 0 {
		t.Error("slack entity_hints is empty")
	}
}

func TestLoadTemplates_MissingDir_FallsBackToDefaults(t *testing.T) {
	r, err := LoadTemplates("/nonexistent/path/that/does/not/exist")
	if err != nil {
		t.Fatalf("LoadTemplates missing dir returned error: %v", err)
	}
	if r == nil {
		t.Fatal("LoadTemplates missing dir returned nil registry")
	}
	// Should have fallen back to defaults
	if r.GetTemplate("slack") == nil {
		t.Error("fallback registry missing slack template")
	}
}

func TestLoadTemplates_EmptyDir_FallsBackToDefaults(t *testing.T) {
	dir := t.TempDir()
	r, err := LoadTemplates(dir)
	if err != nil {
		t.Fatalf("LoadTemplates empty dir returned error: %v", err)
	}
	if r.GetTemplate("linear") == nil {
		t.Error("empty dir fallback missing linear template")
	}
}

func TestLoadTemplates_LoadsYAML(t *testing.T) {
	dir := t.TempDir()
	yaml := []byte(`
name: custom
source: slack
chunk_size: 1234
chunk_overlap: 56
metadata:
  fields:
    - source: channel
      target: channel
      type: string
      required: true
entity_hints:
  - pattern: foo
    type: tech
    confidence: 0.42
`)
	if err := os.WriteFile(filepath.Join(dir, "slack.yaml"), yaml, 0644); err != nil {
		t.Fatal(err)
	}
	r, err := LoadTemplates(dir)
	if err != nil {
		t.Fatalf("LoadTemplates: %v", err)
	}
	tmpl := r.GetTemplate("slack")
	if tmpl == nil {
		t.Fatal("custom slack template not loaded")
	}
	if tmpl.ChunkSize != 1234 {
		t.Errorf("chunk_size = %d, want 1234", tmpl.ChunkSize)
	}
	if tmpl.ChunkOverlap != 56 {
		t.Errorf("chunk_overlap = %d, want 56", tmpl.ChunkOverlap)
	}
	if len(tmpl.EntityHints) != 1 || tmpl.EntityHints[0].Pattern != "foo" {
		t.Errorf("entity_hints = %+v, want one hint with pattern foo", tmpl.EntityHints)
	}
}

func TestLoadTemplates_DerivesSourceFromFilename(t *testing.T) {
	dir := t.TempDir()
	// No `source:` field in YAML — should derive from filename
	yaml := []byte("name: kakaotalk\nchunk_size: 999\n")
	if err := os.WriteFile(filepath.Join(dir, "kakao.yaml"), yaml, 0644); err != nil {
		t.Fatal(err)
	}
	r, err := LoadTemplates(dir)
	if err != nil {
		t.Fatalf("LoadTemplates: %v", err)
	}
	tmpl := r.GetTemplate("kakao")
	if tmpl == nil {
		t.Fatal("kakao template not loaded (source should be derived from filename)")
	}
	if tmpl.ChunkSize != 999 {
		t.Errorf("chunk_size = %d, want 999", tmpl.ChunkSize)
	}
}

func TestGetTemplate_UnknownSource_ReturnsNil(t *testing.T) {
	r := DefaultTemplates()
	if tmpl := r.GetTemplate("unknown"); tmpl != nil {
		t.Errorf("GetTemplate(unknown) = %+v, want nil", tmpl)
	}
}

func TestGetTemplate_NilRegistry_ReturnsNil(t *testing.T) {
	var r *TemplateRegistry
	if tmpl := r.GetTemplate("slack"); tmpl != nil {
		t.Errorf("GetTemplate on nil registry = %+v, want nil", tmpl)
	}
}
