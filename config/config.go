package config

import (
	"strings"
	"fmt"
	"os"
	"strconv"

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
	Resolver     ResolverCfg  `yaml:"resolver"`
	Reranker      RerankerCfg  `yaml:"reranker"`
}

// RerankerCfg configures the cross-encoder reranker (bge-reranker-v2-m3).
// When ServerURL is set and the server is available, the pipeline uses
// cross-encoder reranking (Hindsight §4.2.4). Falls back to LLM reranker
// or RRF order when unavailable.
type RerankerCfg struct {
	ServerURL string `yaml:"server_url"` // e.g., "http://localhost:9997"
	Enabled   bool   `yaml:"enabled"`    // default: false (opt-in)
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
	GlinerURL   string `yaml:"gliner_url"`
	KiwiURL     string `yaml:"kiwi_url"`
	Concurrency int    `yaml:"concurrency"` // parallel LLM extraction goroutines (default: 4)
	// Disable2ndLLM disables the 2nd LLM judgment (Kiwi POS + async judge).
	// When true, only the 1st LLM call + prompt self-filtering is used.
	// Set in config: ner.disable_2nd_llm: true
	Disable2ndLLM bool `yaml:"disable_2nd_llm"`
}

// ResolverCfg configures the entity resolution pipeline.
// This lets users and the system declaratively manage special cases:
//   - Manual aliases (닉네임 → canonical person)
//   - Ambiguous name disambiguation (영훈 → 천영훈 or 이영훈)
//   - Blocklist (LLM garbage, Slack IDs, non-person entries)
//   - Type overrides (bot packages → artifact)
//   - Honorific suffixes (custom list, overrides built-in)
//   - Extra surnames (beyond the built-in 280)
type ResolverCfg struct {
	// Manual aliases: maps a name/닉네임 to a source_uri.
	// e.g. {"현첼로님": "slack://user/U081FQT6ZB5", "애용이": "slack://user/U0827J85M0A"}
	// These are injected into nameIndex at startup, before any LLM extraction.
	Aliases map[string]string `yaml:"aliases"`

	// Disambiguation: resolves ambiguous names to a specific source_uri.
	// When the resolver finds multiple matches for a name, it checks this map.
	// e.g. {"영훈": "slack://user/U0827J85M0A"}  # 영훈 → 천영훈 (not 이영훈)
	// If not specified, ambiguous names are left unresolved (safe default).
	Disambiguation map[string]string `yaml:"disambiguation"`

	// Blocklist: names that should NEVER be resolved or created as person nodes.
	// LLM-extracted entities matching these are dropped entirely.
	// e.g. ["UNLDWA60M", "pointer0616", "gpt형님"]
	Blocklist []string `yaml:"blocklist"`

	// Type overrides: forces an entity name to a specific type.
	// e.g. {"alice4_main": "artifact", "Slackbot": "artifact"}
	TypeOverrides map[string]string `yaml:"type_overrides"`

	// Extra honorific suffixes to strip (merged with built-in list).
	// e.g. ["사장님", "원장님"]
	ExtraHonorifics []string `yaml:"extra_honorifics"`

	// Extra surnames to recognize (merged with built-in 280 surnames).
	// e.g. ["봉", "옥"]
	ExtraSurnames []string `yaml:"extra_surnames"`

	// Fuzzy matching threshold (0.0–1.0). Default 0.9.
	// Lower = more permissive (more false positives), higher = stricter.
	FuzzyThreshold float64 `yaml:"fuzzy_threshold"`

	// Disable fuzzy matching entirely (Tier 3). Default false.
	DisableFuzzy bool `yaml:"disable_fuzzy"`

	// Context rules: channel-conditional disambiguation.
	// When a name is ambiguous (multiple matches in nameIndex), the resolver
	// checks these rules to pick the right person based on which channel
	// the mention appeared in.
	//
	// Example:
	//   context_rules:
	//     - when:
	//         channel: "01_edie"
	//       resolve:
	//         "영훈": "slack://user/U0AD537AMKJ"  # 에디팀 → 이영훈
	//     - when:
	//         channel: "02_software"
	//       resolve:
	//         "영훈": "slack://user/U0827J85M0A"  # SW3 → 천영훈
	//
	// Rules are evaluated in order. First match wins.
	// If no rule matches, falls through to global disambiguation, then
	// to the safe default (ambiguous → new node).
	ContextRules []ContextRule `yaml:"context_rules"`
}

// ContextRule defines a channel-conditional disambiguation rule.
type ContextRule struct {
	// When specifies the condition. Currently only "channel" is supported.
	// Channel matching is case-insensitive substring match.
	When ContextCondition `yaml:"when"`

	// Resolve maps ambiguous names to preferred source URIs.
	// e.g., {"영훈": "slack://user/U0AD537AMKJ"}
	Resolve map[string]string `yaml:"resolve"`
}

// ContextCondition defines when a context rule applies.
type ContextCondition struct {
	// Channel matches the chunk's channel name (case-insensitive substring).
	// e.g., "01_edie" matches any channel containing "01_edie".
	Channel string `yaml:"channel"`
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
			GlinerURL:   DefaultNERGlinerURL,
			KiwiURL:     DefaultNERKiwiURL,
			Concurrency: 4,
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

	// Load resolver config from config/resolver.yaml (committed).
	// This is the canonical location for entity resolution special cases.
	// workspace/config.yaml's resolver section (if any) is overridden by this.
	resolverPath := expandHome("~/.hermes/plugins/hyuncello_kg/config/resolver.yaml")
	if data, err := os.ReadFile(resolverPath); err == nil {
		resolverOnly := &Config{}
		if err := yaml.Unmarshal(data, resolverOnly); err == nil {
			// Only overlay the resolver section
			cfg.Resolver = resolverOnly.Resolver
		}
	}

	// Load local override (gitignored, user-specific).
	// The local file overlays the base config — any keys present in local
	// override the base. This lets users keep their personal resolver rules
	// without touching the committed config.
	localPath := expandHome("~/.hermes/plugins/hyuncello_kg/config/resolver.local.yaml")
	if data, err := os.ReadFile(localPath); err == nil {
		localCfg := &Config{}
		if err := yaml.Unmarshal(data, localCfg); err == nil {
			overlayResolverConfig(&cfg.Resolver, &localCfg.Resolver)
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
	if v := os.Getenv("HYKG_NER_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.NER.Concurrency = n
		}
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

// overlayResolverConfig merges local resolver config over base.
// Non-empty values in local override base. Maps and slices are merged
// (local entries added to base, local keys override on conflict).
func overlayResolverConfig(base, local *ResolverCfg) {
	if local == nil {
		return
	}
	// Aliases: merge (local overrides on key conflict)
	for k, v := range local.Aliases {
		if base.Aliases == nil {
			base.Aliases = make(map[string]string)
		}
		base.Aliases[k] = v
	}
	// Disambiguation: merge
	for k, v := range local.Disambiguation {
		if base.Disambiguation == nil {
			base.Disambiguation = make(map[string]string)
		}
		base.Disambiguation[k] = v
	}
	// Blocklist: append (dedup)
	for _, name := range local.Blocklist {
		found := false
		for _, existing := range base.Blocklist {
			if existing == name {
				found = true
				break
			}
		}
		if !found {
			base.Blocklist = append(base.Blocklist, name)
		}
	}
	// TypeOverrides: merge
	for k, v := range local.TypeOverrides {
		if base.TypeOverrides == nil {
			base.TypeOverrides = make(map[string]string)
		}
		base.TypeOverrides[k] = v
	}
	// ExtraHonorifics: append (dedup)
	for _, h := range local.ExtraHonorifics {
		found := false
		for _, existing := range base.ExtraHonorifics {
			if existing == h {
				found = true
				break
			}
		}
		if !found {
			base.ExtraHonorifics = append(base.ExtraHonorifics, h)
		}
	}
	// ExtraSurnames: append (dedup)
	for _, s := range local.ExtraSurnames {
		found := false
		for _, existing := range base.ExtraSurnames {
			if existing == s {
				found = true
				break
			}
		}
		if !found {
			base.ExtraSurnames = append(base.ExtraSurnames, s)
		}
	}
	// FuzzyThreshold: local overrides if > 0
	if local.FuzzyThreshold > 0 {
		base.FuzzyThreshold = local.FuzzyThreshold
	}
	// DisableFuzzy: local overrides if true
	if local.DisableFuzzy {
		base.DisableFuzzy = true
	}
	// ContextRules: append (local rules take priority by order)
	base.ContextRules = append(base.ContextRules, local.ContextRules...)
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
