package ingest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// SourceTemplate defines how to process a specific data source.
type SourceTemplate struct {
	Name         string       `yaml:"name"`
	Source       string       `yaml:"source"`        // "slack", "linear", "notion", "kakao"
	ChunkSize    int          `yaml:"chunk_size"`     // max chars per chunk
	ChunkOverlap int          `yaml:"chunk_overlap"`  // overlap between chunks
	Metadata     MetadataRule `yaml:"metadata"`      // metadata extraction rules
	EntityHints  []EntityHint `yaml:"entity_hints"`   // hints for NER
}

// MetadataRule defines the set of metadata field mappings for a source.
type MetadataRule struct {
	Fields []FieldMapping `yaml:"fields"`
}

// FieldMapping maps a raw-data field to a metadata field.
type FieldMapping struct {
	Source   string `yaml:"source"`   // field name in raw data
	Target   string `yaml:"target"`   // field name in metadata
	Type     string `yaml:"type"`     // "string", "int", "timestamp", "user_id"
	Required bool   `yaml:"required"`
}

// EntityHint is a NER hint: a pattern plus the entity type it suggests.
type EntityHint struct {
	Pattern    string  `yaml:"pattern"`    // regex or keyword pattern
	Type       string  `yaml:"type"`       // entity type hint: person, org, concept, tech
	Confidence float64 `yaml:"confidence"`
}

// TemplateRegistry holds loaded templates keyed by source name.
type TemplateRegistry struct {
	templates map[string]*SourceTemplate
}

// LoadTemplates loads all YAML templates from a directory.
// If the directory does not exist or contains no .yaml files, it gracefully
// falls back to DefaultTemplates().
func LoadTemplates(dir string) (*TemplateRegistry, error) {
	// Graceful fallback: missing directory → defaults
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultTemplates(), nil
		}
		return nil, fmt.Errorf("read templates dir %q: %w", dir, err)
	}

	registry := &TemplateRegistry{templates: make(map[string]*SourceTemplate)}
	loaded := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read template %s: %w", path, err)
		}
		var t SourceTemplate
		if err := yaml.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("parse template %s: %w", path, err)
		}
		if t.Source == "" {
			// Derive source from filename (e.g., "slack.yaml" → "slack")
			t.Source = strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
		}
		if t.Name == "" {
			t.Name = t.Source
		}
		registry.templates[t.Source] = &t
		loaded++
	}

	// If no YAML files were found, fall back to defaults so callers always
	// get a usable registry.
	if loaded == 0 {
		return DefaultTemplates(), nil
	}
	return registry, nil
}

// GetTemplate returns the template for a source, or nil if not found.
func (r *TemplateRegistry) GetTemplate(source string) *SourceTemplate {
	if r == nil || r.templates == nil {
		return nil
	}
	return r.templates[source]
}

// Sources returns the list of source names with loaded templates.
func (r *TemplateRegistry) Sources() []string {
	if r == nil || r.templates == nil {
		return nil
	}
	out := make([]string, 0, len(r.templates))
	for k := range r.templates {
		out = append(out, k)
	}
	return out
}

// DefaultTemplates returns built-in default templates for all known sources.
// These are used when no YAML template directory is configured or found.
func DefaultTemplates() *TemplateRegistry {
	return &TemplateRegistry{templates: map[string]*SourceTemplate{
		"slack":  defaultSlackTemplate(),
		"linear": defaultLinearTemplate(),
		"notion": defaultNotionTemplate(),
		"kakao":  defaultKakaoTemplate(),
	}}
}

func defaultSlackTemplate() *SourceTemplate {
	return &SourceTemplate{
		Name:         "slack",
		Source:       "slack",
		ChunkSize:    2000,
		ChunkOverlap: 200,
		Metadata: MetadataRule{Fields: []FieldMapping{
			{Source: "channel", Target: "channel", Type: "string", Required: true},
			{Source: "user", Target: "user_id", Type: "user_id", Required: true},
			{Source: "ts", Target: "timestamp", Type: "timestamp", Required: true},
			{Source: "thread_ts", Target: "thread_ts", Type: "timestamp", Required: false},
		}},
		EntityHints: []EntityHint{
			{Pattern: "[가-힣]{2,4}", Type: "person", Confidence: 0.6},
			{Pattern: "Go|Rust|Python|DuckDB|gRPC|Kubernetes", Type: "tech", Confidence: 0.8},
		},
	}
}

func defaultLinearTemplate() *SourceTemplate {
	return &SourceTemplate{
		Name:         "linear",
		Source:       "linear",
		ChunkSize:    1500,
		ChunkOverlap: 150,
		Metadata: MetadataRule{Fields: []FieldMapping{
			{Source: "team", Target: "team", Type: "string", Required: true},
			{Source: "project", Target: "project", Type: "string", Required: false},
			{Source: "state", Target: "state", Type: "string", Required: true},
			{Source: "priority", Target: "priority", Type: "int", Required: false},
			{Source: "assignee", Target: "assignee", Type: "user_id", Required: false},
		}},
		EntityHints: []EntityHint{
			{Pattern: "[A-Z]{2,4}-\\d+", Type: "concept", Confidence: 0.9},
			{Pattern: "bug|feature|improvement|chore", Type: "concept", Confidence: 0.7},
		},
	}
}

func defaultNotionTemplate() *SourceTemplate {
	return &SourceTemplate{
		Name:         "notion",
		Source:       "notion",
		ChunkSize:    3000,
		ChunkOverlap: 300,
		Metadata: MetadataRule{Fields: []FieldMapping{
			{Source: "id", Target: "page_id", Type: "string", Required: true},
			{Source: "parent", Target: "parent_id", Type: "string", Required: false},
			{Source: "title", Target: "title", Type: "string", Required: true},
			{Source: "status", Target: "status", Type: "string", Required: false},
		}},
		EntityHints: []EntityHint{
			{Pattern: "프로젝트|회의|리뷰|계획", Type: "concept", Confidence: 0.7},
			{Pattern: "[가-힣]{2,4}", Type: "person", Confidence: 0.5},
		},
	}
}

func defaultKakaoTemplate() *SourceTemplate {
	return &SourceTemplate{
		Name:         "kakao",
		Source:       "kakao",
		ChunkSize:    1500,
		ChunkOverlap: 100,
		Metadata: MetadataRule{Fields: []FieldMapping{
			{Source: "chatroom", Target: "chatroom", Type: "string", Required: true},
			{Source: "sender", Target: "sender", Type: "user_id", Required: true},
			{Source: "timestamp", Target: "timestamp", Type: "timestamp", Required: true},
		}},
		EntityHints: []EntityHint{
			{Pattern: "[가-힣]{2,4}", Type: "person", Confidence: 0.6},
		},
	}
}
