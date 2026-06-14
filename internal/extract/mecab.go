package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// MecabExtractor extracts entities via MeCab HTTP server (tier 3).
// Falls back to heuristic extraction if the server is unavailable.
//
// Server endpoints (mecab-server on :9997):
//   GET  /health
//   POST /tokenize  {"text": "...", "format": "json"}
type MecabExtractor struct {
	baseURL    string
	httpClient *http.Client
	manager    *ServerManager
	lazyStart  bool
	minLen     int
}

// NewMecabExtractor creates a MeCab HTTP client.
// baseURL defaults to "http://localhost:9997".
func NewMecabExtractor(baseURL string) *MecabExtractor {
	if baseURL == "" {
		baseURL = "http://localhost:9997"
	}
	e := &MecabExtractor{
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		lazyStart:  true,
		minLen:     2,
	}
	e.manager = NewServerManager(ServerConfig{
		Name:     "mecab",
		BaseURL:  baseURL,
		StartCmd: "launchctl kickstart gui/$(id -u)/com.hyuncello.mecab-server",
		MaxWait:  30 * time.Second,
	})
	return e
}

// NewMecabExtractorWithPath creates a MecabExtractor with a custom baseURL
// and disables lazy start (for testing).
func NewMecabExtractorWithPath(mecabPath string) *MecabExtractor {
	return &MecabExtractor{
		baseURL:    mecabPath,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		lazyStart:  false,
		minLen:     2,
	}
}

func (e *MecabExtractor) Name() string { return "mecab" }

// Extract calls the MeCab server to extract noun entities.
// Falls back to heuristic extraction if the server is unavailable.
func (e *MecabExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "mecab"}, nil
	}

	result, err := e.doExtract(text)
	if err == nil {
		return result, nil
	}

	// Connection failure — try lazy start
	if e.lazyStart && e.manager != nil {
		log.Printf("[mecab] server call failed: %v — attempting lazy start", err)
		if startErr := e.manager.EnsureRunning(context.Background()); startErr != nil {
			log.Printf("[mecab] lazy start failed: %v — using heuristic fallback", startErr)
			return &ExtractResult{
				Entities: e.extractHeuristic(text),
				Method:   "mecab",
				Count:    0,
			}, nil
		}
		// Retry once after server is up
		result, err = e.doExtract(text)
		if err == nil {
			return result, nil
		}
	}

	// Server unavailable — heuristic fallback
	log.Printf("[mecab] server unavailable: %v — using heuristic fallback", err)
	entities := e.extractHeuristic(text)
	return &ExtractResult{
		Entities: entities,
		Method:   "mecab",
		Count:    len(entities),
	}, nil
}

func (e *MecabExtractor) doExtract(text string) (*ExtractResult, error) {
	reqBody := map[string]any{"text": text, "format": "json"}
	body, _ := json.Marshal(reqBody)

	req, err := http.NewRequest("POST", e.baseURL+"/tokenize", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mecab request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mecab call %s: %w", e.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("mecab HTTP %d: %s", resp.StatusCode, string(respBody[:min(len(respBody), 200)]))
	}

	var data struct {
		Tokens []struct {
			Form string `json:"form"`
			Tag  string `json:"tag"`
		} `json:"tokens"`
		ElapsedMs float64 `json:"elapsed_ms"`
		Error     string  `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("mecab decode: %w", err)
	}
	if data.Error != "" {
		return nil, fmt.Errorf("mecab error: %s", data.Error)
	}

	entities := make([]Entity, 0)
	seen := make(map[string]bool)
	for _, tok := range data.Tokens {
		if !isNounTag(tok.Tag) {
			continue
		}
		if len([]rune(tok.Form)) < e.minLen {
			continue
		}
		if seen[tok.Form] {
			continue
		}
		seen[tok.Form] = true

		entityType := nounType(tok.Tag)
		entities = append(entities, Entity{
			Name:       tok.Form,
			Type:       entityType,
			Source:     "mecab",
			Confidence: 0, // PipelineExtractor will assign via mecabConfidence()
			Tier:       3,
		})
	}

	return &ExtractResult{
		Entities: entities,
		Method:   "mecab",
		Count:    len(entities),
	}, nil
}

// --- Heuristic fallback (when mecab-server is unavailable) ---

func (e *MecabExtractor) extractHeuristic(text string) []Entity {
	var entities []Entity
	seen := make(map[string]bool)

	// 1) Korean runs — heuristic min 3 chars (2-char nouns like 로봇/축구 are MeCab's job)
	koreanRuns := extractKoreanRuns(text)
	for _, run := range koreanRuns {
		if len([]rune(run)) >= 3 && len([]rune(run)) >= e.minLen && !seen[run] {
			seen[run] = true
			entities = append(entities, Entity{
				Name:       run,
				Type:       "person_or_concept",
				Source:     "heuristic",
				Confidence: 0.15,
				Tier:       4,
			})
		}
	}

	// 2) English capitalized words
	engEntities := extractCapitalized(text)
	for _, ent := range engEntities {
		if !seen[ent.Name] {
			seen[ent.Name] = true
			entities = append(entities, ent)
		}
	}

	// 3) Version/date patterns
	versionEntities := extractPatterns(text)
	for _, ent := range versionEntities {
		if !seen[ent.Name] {
			seen[ent.Name] = true
			entities = append(entities, ent)
		}
	}

	return entities
}

// --- MeCab POS tag classification (legacy feature-string + server tag) ---

// isNounTag returns true for noun-like MeCab features.
// Whitelist: NNP(고유명사), NNG(일반명사), SL(외래어) only.
// NR(수사), NNBC(의존명사) excluded — too noisy for Korean NER.
func isNounTag(feature string) bool {
	if feature == "" {
		return false
	}
	// Bare POS tag from server
	if !strings.Contains(feature, ",") {
		switch feature {
		case "NNP", "NNG", "SL":
			return true
		default:
			return false
		}
	}
	// Full MeCab feature string — first comma-separated field is POS tag
	pos := strings.SplitN(feature, ",", 2)[0]
	switch pos {
	case "NNP", "NNG", "SL":
		return true
	default:
		return false
	}
}

// nounType maps a MeCab feature to an entity type.
// Accepts both full feature strings and bare POS tags.
func nounType(feature string) string {
	if feature == "" {
		return "noun"
	}

	// Bare POS tag from server — no semantic sub-type available
	if !strings.Contains(feature, ",") {
		switch feature {
		case "NNP":
			return "proper_noun"
		case "NNG":
			return "common_noun"
		case "SL":
			return "loanword"
		default:
			return "noun"
		}
	}

	// Full MeCab feature string: "POS,semantic,*,surface,*,*,*,*"
	parts := strings.Split(feature, ",")
	pos := parts[0]

	if pos == "NNP" && len(parts) >= 2 {
		semantic := parts[1]
		switch semantic {
		case "인명":
			return "person"
		case "지명":
			return "location"
		case "조직":
			return "organization"
		}
	}

	switch pos {
	case "NNP":
		return "proper_noun"
	case "NNG", "명사":
		return "common_noun"
	default:
		return "noun"
	}
}

// parseMeCabOutput parses raw MeCab stdout into entities.
// Kept for backward compatibility and testing — the server mode returns pre-parsed JSON.
func (e *MecabExtractor) parseMeCabOutput(output string) []Entity {
	var entities []Entity
	seen := make(map[string]bool)

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "EOS" {
			continue
		}
		parts := strings.SplitN(line, "	", 2)
		if len(parts) < 2 {
			continue
		}
		surface := parts[0]
		feature := parts[1]

		if !isNounTag(feature) {
			continue
		}
		if len([]rune(surface)) < e.minLen {
			continue
		}
		if seen[surface] {
			continue
		}
		seen[surface] = true

		entityType := nounType(feature)
		entities = append(entities, Entity{
			Name:       surface,
			Type:       entityType,
			Source:     "mecab",
			Confidence: 0,
			Tier:       3,
		})
	}

	return entities
}

// extractKoreanRuns extracts runs of Korean characters (2+ runes).
func extractKoreanRuns(text string) []string {
	var results []string
	runes := []rune(text)
	start := -1

	for i, r := range runes {
		isKorean := (r >= 0xAC00 && r <= 0xD7A3) || (r >= 0x3130 && r <= 0x318F)
		if isKorean {
			if start == -1 {
				start = i
			}
		} else {
			if start != -1 && i-start >= 2 {
				results = append(results, string(runes[start:i]))
			}
			start = -1
		}
	}
	// Handle trailing
	if start != -1 && len(runes)-start >= 2 {
		results = append(results, string(runes[start:]))
	}

	return results
}

// extractCapitalized extracts English capitalized words (potential proper nouns).
func extractCapitalized(text string) []Entity {
	var entities []Entity
	fields := strings.Fields(text)
	for _, f := range fields {
		f = strings.Trim(f, ".,;:!?()[]{}\\\"'")
		if len(f) >= 2 {
			runes := []rune(f)
			if unicode.IsUpper(runes[0]) && len(runes) > 1 {
				alphaCount := 0
				for _, r := range runes {
					if unicode.IsLetter(r) {
						alphaCount++
					}
				}
				if alphaCount == len(runes) {
					entities = append(entities, Entity{
						Name:       f,
						Type:       "person_or_org",
						Source:     "heuristic",
						Confidence: 0.15,
						Tier:       4,
					})
				}
			}
		}
	}
	return entities
}

// extractPatterns extracts version numbers and date-like patterns.
func extractPatterns(text string) []Entity {
	var entities []Entity
	fields := strings.Fields(text)
	for _, f := range fields {
		if strings.HasPrefix(f, "v") && len(f) > 1 {
			entities = append(entities, Entity{
				Name:       f,
				Type:       "version",
				Source:     "heuristic",
				Confidence: 0.15,
				Tier:       4,
			})
		}
	}
	return entities
}
