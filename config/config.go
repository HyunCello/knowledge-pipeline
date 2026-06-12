package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config holds all application configuration.
type Config struct {
	DBPath    string       `yaml:"db_path"`
	Embedding EmbeddingCfg `yaml:"embedding"`
	Server    ServerCfg    `yaml:"server"`
	NER       NERCfg       `yaml:"ner"`
}

// EmbeddingCfg configures the embedding API endpoint.
type EmbeddingCfg struct {
	APIBase   string `yaml:"api_base"`
	Model     string `yaml:"model"`
	APIKey    string `yaml:"api_key"`
	Dimension int    `yaml:"dimension"`
}

// ServerCfg configures the server mode.
type ServerCfg struct {
	Addr string `yaml:"addr"`
}

// NERCfg configures the NER pipeline endpoints.
type NERCfg struct {
	GlinerURL string `yaml:"gliner_url"`
	KiwiURL   string `yaml:"kiwi_url"`
}

// Default workspace paths
const (
	DefaultDBRelPath    = "~/.hermes/plugins/hyuncello_kg/workspace/duckdb_kg.duckdb"
	DefaultEmbedAPI     = "https://llm.arobot4all.dev/v1"
	DefaultEmbedModel   = "KURE-v1"
	DefaultDimension    = 1024
	DefaultNERGlinerURL = "http://localhost:9999"
	DefaultNERKiwiURL   = "http://localhost:9998"
)

// Load reads configuration from YAML file and environment variables.
// Env vars take precedence: HYKG_DB_PATH, HYKG_EMBED_API_BASE, HYKG_EMBED_MODEL, HYKG_EMBED_API_KEY.
func Load(path string) (*Config, error) {
	cfg := &Config{
		DBPath: expandHome(DefaultDBRelPath),
		Embedding: EmbeddingCfg{
			APIBase:   DefaultEmbedAPI,
			Model:     DefaultEmbedModel,
			Dimension: DefaultDimension,
		},
		NER: NERCfg{
			GlinerURL: DefaultNERGlinerURL,
			KiwiURL:   DefaultNERKiwiURL,
		},
	}

	// Try YAML file
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse config YAML: %w", err)
			}
			cfg.DBPath = expandHome(cfg.DBPath)
		}
	}

	// Try auto-discover config
	if path == "" {
		autoPath := expandHome("~/.hermes/plugins/hyuncello_kg/workspace/config.yaml")
		if data, err := os.ReadFile(autoPath); err == nil {
			yaml.Unmarshal(data, cfg)
			cfg.DBPath = expandHome(cfg.DBPath)
		}
	}

	// Environment variables override
	if v := os.Getenv("HYKG_DB_PATH"); v != "" {
		cfg.DBPath = expandHome(v)
	}
	if v := os.Getenv("HYKG_EMBED_API_BASE"); v != "" {
		cfg.Embedding.APIBase = v
	}
	if v := os.Getenv("HYKG_EMBED_MODEL"); v != "" {
		cfg.Embedding.Model = v
	}
	if v := os.Getenv("HYKG_EMBED_API_KEY"); v != "" {
		cfg.Embedding.APIKey = v
	}
	if v := os.Getenv("HYKG_NER_GLINER_URL"); v != "" {
		cfg.NER.GlinerURL = v
	}
	if v := os.Getenv("HYKG_NER_KIWI_URL"); v != "" {
		cfg.NER.KiwiURL = v
	}

	return cfg, nil
}

// expandHome expands ~ to the home directory.
func expandHome(path string) string {
	if len(path) > 0 && path[0] == '~' {
		home, _ := os.UserHomeDir()
		// path[1:] starts with '/' — filepath.Join would treat it as absolute
		// and discard home, so use string concatenation instead.
		return home + path[1:]
	}
	return path
}
