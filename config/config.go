package config

import (
	"strings"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config holds all application configuration.
type Config struct {
	DBPath       string       `yaml:"db_path"`
	RawDir       string       `yaml:"raw_dir"`
	Embedding    EmbeddingCfg `yaml:"embedding"`
	LLM          LLMCfg       `yaml:"llm"`
	Server       ServerCfg    `yaml:"server"`
	NER          NERCfg       `yaml:"ner"`
	TemplatesDir string       `yaml:"templates_dir"`
	Neo4j        Neo4jCfg     `yaml:"neo4j"`
}

// Neo4jCfg configures the Neo4j connection (optional — when URI is set, the
// CLI uses Neo4j instead of DuckDB).
type Neo4jCfg struct {
	URI      string `yaml:"uri"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// LLMCfg configures the LLM API endpoint for relation extraction.
type LLMCfg struct {
	APIBase string `yaml:"api_base"`
	Model   string `yaml:"model"`
	APIKey  string `yaml:"api_key"`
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
	DefaultLLMAPI       = "https://llm.arobot4all.dev/v1"
	DefaultLLMModel     = "GLM-5.2-Instant"
	DefaultNERGlinerURL  = "http://localhost:9999"
	DefaultNERKiwiURL    = "http://localhost:9998"
	DefaultTemplatesDir  = "~/.hermes/plugins/hyuncello_kg/templates"
	DefaultRawDir        = "~/.hermes/plugins/hyuncello_kg/workspace/raw"
)

// Load reads configuration from YAML file and environment variables.
// Env vars take precedence: HYKG_DB_PATH, HYKG_EMBED_API_BASE, HYKG_EMBED_MODEL, HYKG_EMBED_API_KEY.
func Load(path string) (*Config, error) {
	cfg := &Config{
		DBPath: expandHome(DefaultDBRelPath),
		RawDir: expandHome(DefaultRawDir),
		Embedding: EmbeddingCfg{
			APIBase:   DefaultEmbedAPI,
			Model:     DefaultEmbedModel,
			Dimension: DefaultDimension,
		},
		LLM: LLMCfg{
			APIBase: DefaultLLMAPI,
			Model:   DefaultLLMModel,
		},
		NER: NERCfg{
			GlinerURL: DefaultNERGlinerURL,
			KiwiURL:   DefaultNERKiwiURL,
		},
		TemplatesDir: expandHome(DefaultTemplatesDir),
	}

	// Try YAML file
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse config YAML: %w", err)
			}
			cfg.DBPath = expandHome(cfg.DBPath)
			if cfg.TemplatesDir != "" {
				cfg.TemplatesDir = expandHome(cfg.TemplatesDir)
			}
		}
	}

	// Try auto-discover config
	if path == "" {
		autoPath := expandHome("~/.hermes/plugins/hyuncello_kg/workspace/config.yaml")
		if data, err := os.ReadFile(autoPath); err == nil {
			yaml.Unmarshal(data, cfg)
			cfg.DBPath = expandHome(cfg.DBPath)
			if cfg.TemplatesDir != "" {
				cfg.TemplatesDir = expandHome(cfg.TemplatesDir)
			}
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
	if v := os.Getenv("HYKG_LLM_API_BASE"); v != "" {
		cfg.LLM.APIBase = v
	}
	if v := os.Getenv("HYKG_LLM_MODEL"); v != "" {
		cfg.LLM.Model = v
	}
	if v := os.Getenv("HYKG_LLM_API_KEY"); v != "" {
		cfg.LLM.APIKey = v
	}
	// Fallback: AROBOT_API_KEY is the same key used for LLM API
	if cfg.LLM.APIKey == "" {
		if v := os.Getenv("AROBOT_API_KEY"); v != "" {
			cfg.LLM.APIKey = v
		}
	}
	// Fallback: embedding API key
	if cfg.Embedding.APIKey == "" {
		if v := os.Getenv("AROBOT_API_KEY"); v != "" {
			cfg.Embedding.APIKey = v
		}
	}
	if v := os.Getenv("HYKG_TEMPLATES_DIR"); v != "" {
		cfg.TemplatesDir = expandHome(v)
	}

	// Neo4j env overrides
	if v := os.Getenv("NEO4J_URI"); v != "" {
		cfg.Neo4j.URI = v
	}
	if v := os.Getenv("NEO4J_USERNAME"); v != "" {
		cfg.Neo4j.Username = v
	}
	if v := os.Getenv("NEO4J_PASSWORD"); v != "" {
		cfg.Neo4j.Password = v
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


// ReadEnvKeyValue reads a specific key from ~/.hermes/.env
func ReadEnvKeyValue(key string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(home + "/.hermes/.env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		if k == key {
			return v
		}
	}
	return ""
}

// ReadEnvFile reads LINEAR_API_KEY from ~/.hermes/.env
// Deprecated: use ReadEnvKeyValue instead
func ReadEnvFile(existing string) string {
	if existing != "" {
		return existing
	}
	return ReadEnvKeyValue("LINEAR_API_KEY")
}
