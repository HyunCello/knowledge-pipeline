package config

import (
	"os"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	// Load("") uses auto-discover which may pick up workspace/config.yaml.
	// We verify that the Config struct is properly initialized and non-nil.
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\") returned error: %v", err)
	}
	if cfg == nil {
		t.Fatal("Load(\"\") returned nil config")
	}

	// Verify essential fields are non-empty
	if cfg.DBPath == "" {
		t.Error("DBPath should not be empty")
	}
	if cfg.Embedding.APIBase == "" {
		t.Error("Embedding.APIBase should not be empty")
	}
	if cfg.Embedding.Model == "" {
		t.Error("Embedding.Model should not be empty")
	}
	if cfg.Embedding.Dimension <= 0 {
		t.Errorf("Embedding.Dimension should be positive, got %d", cfg.Embedding.Dimension)
	}
	if cfg.NER.GlinerURL == "" {
		t.Error("NER.GlinerURL should not be empty")
	}
	if cfg.NER.KiwiURL == "" {
		t.Error("NER.KiwiURL should not be empty")
	}
}

func TestDefaultConstants(t *testing.T) {
	// Verify the default constants are defined correctly
	if DefaultEmbedAPI == "" {
		t.Error("DefaultEmbedAPI should not be empty")
	}
	if DefaultEmbedModel == "" {
		t.Error("DefaultEmbedModel should not be empty")
	}
	if DefaultDimension <= 0 {
		t.Errorf("DefaultDimension should be positive, got %d", DefaultDimension)
	}
	if DefaultDBRelPath == "" {
		t.Error("DefaultDBRelPath should not be empty")
	}
}

func TestLoadConfigFromYAML(t *testing.T) {
	// Create a temporary YAML config file with explicit path
	content := []byte(`
db_path: /tmp/test_kg.duckdb
embedding:
  api_base: http://localhost:8080/v1
  model: test-model
  dimension: 512
ner:
  gliner_url: http://localhost:8888
  kiwi_url: http://localhost:8887
`)
	tmpFile, err := os.CreateTemp("", "config-*.yaml")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.Write(content); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}
	tmpFile.Close()

	cfg, err := Load(tmpFile.Name())
	if err != nil {
		t.Fatalf("Load(%q) returned error: %v", tmpFile.Name(), err)
	}

	if cfg.DBPath != "/tmp/test_kg.duckdb" {
		t.Errorf("DBPath = %q, want %q", cfg.DBPath, "/tmp/test_kg.duckdb")
	}
	if cfg.Embedding.APIBase != "http://localhost:8080/v1" {
		t.Errorf("Embedding.APIBase = %q, want %q", cfg.Embedding.APIBase, "http://localhost:8080/v1")
	}
	if cfg.Embedding.Model != "test-model" {
		t.Errorf("Embedding.Model = %q, want %q", cfg.Embedding.Model, "test-model")
	}
	if cfg.Embedding.Dimension != 512 {
		t.Errorf("Embedding.Dimension = %d, want %d", cfg.Embedding.Dimension, 512)
	}
}

func TestEnvOverride(t *testing.T) {
	os.Setenv("HYKG_DB_PATH", "/env/test.duckdb")
	defer os.Unsetenv("HYKG_DB_PATH")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.DBPath != "/env/test.duckdb" {
		t.Errorf("DBPath = %q, want %q (env override)", cfg.DBPath, "/env/test.duckdb")
	}
}
