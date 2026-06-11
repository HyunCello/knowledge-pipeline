package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

// KiwiExtractor extracts noun entities via Kiwi HTTP server (tier 2).
// POST /tokenize → {tokens: [{form, tag, start, len}]}
// Filters NNP/NNG tokens and maps them to entity types.
// On connection failure, attempts lazy start via launchd and retries.
type KiwiExtractor struct {
	baseURL    string
	httpClient *http.Client
	manager    *ServerManager
	lazyStart  bool
}

// NewKiwiExtractor creates a Kiwi HTTP client.
// baseURL defaults to "http://localhost:9998".
// On connection failure, lazy starts via launchd and retries.
// Set lazyStart=false for tests.
func NewKiwiExtractor(baseURL string, lazyStart ...bool) *KiwiExtractor {
	ls := true
	if len(lazyStart) > 0 {
		ls = lazyStart[0]
	}
	if baseURL == "" {
		baseURL = "http://localhost:9998"
	}
	e := &KiwiExtractor{
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		lazyStart:  ls,
	}
	if ls {
		e.manager = NewServerManager(ServerConfig{
			Name:     "kiwi",
			BaseURL:  baseURL,
			StartCmd: "launchctl kickstart gui/$(id -u)/com.hyuncello.kiwi-server",
			MaxWait:  30 * time.Second,
		})
	}
	return e
}

func (e *KiwiExtractor) Name() string { return "kiwi" }

func (e *KiwiExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "kiwi"}, nil
	}

	result, err := e.doExtract(text)
	if err == nil {
		return result, nil
	}

	// Connection failure — try lazy start
	if e.lazyStart && e.manager != nil {
		log.Printf("[kiwi] connection failed: %v — attempting lazy start", err)
		if startErr := e.manager.EnsureRunning(context.Background()); startErr != nil {
			return nil, fmt.Errorf("kiwi lazy start failed: %w (original error: %v)", startErr, err)
		}
		// Retry once after server is up
		return e.doExtract(text)
	}

	return nil, err
}

func (e *KiwiExtractor) doExtract(text string) (*ExtractResult, error) {
	reqBody := map[string]any{"text": text, "format": "json"}
	body, _ := json.Marshal(reqBody)

	req, err := http.NewRequest("POST", e.baseURL+"/tokenize", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("kiwi request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kiwi call %s: %w", e.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("kiwi HTTP %d: %s", resp.StatusCode, string(respBody[:min(len(respBody), 200)]))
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
		return nil, fmt.Errorf("kiwi decode: %w", err)
	}
	if data.Error != "" {
		return nil, fmt.Errorf("kiwi error: %s", data.Error)
	}

	entities := make([]Entity, 0)
	seen := make(map[string]bool)
	for _, tok := range data.Tokens {
		if !isKiwiNounTag(tok.Tag) {
			continue
		}
		if len([]rune(tok.Form)) < 2 {
			continue
		}
		if seen[tok.Form] {
			continue
		}
		seen[tok.Form] = true

		entityType := kiwiTagToType(tok.Tag)
		confidence := kiwiConfidence(tok.Tag)

		entities = append(entities, Entity{
			Name:       tok.Form,
			Type:       entityType,
			Source:     "kiwi",
			Confidence: confidence,
			Tier:       2,
		})
	}

	return &ExtractResult{
		Entities: entities,
		Method:   "kiwi",
		Count:    len(entities),
	}, nil
}

// isKiwiNounTag returns true for Kiwi POS tags we consider entities.
// NNP=고유명사, NNG=일반명사, SL=외국어(영어)
func isKiwiNounTag(tag string) bool {
	switch tag {
	case "NNP", "NNG", "SL":
		return true
	default:
		return false
	}
}

// kiwiTagToType maps Kiwi POS tags to entity types.
func kiwiTagToType(tag string) string {
	switch tag {
	case "NNP":
		return "proper_noun"
	case "NNG":
		return "common_noun"
	case "SL":
		return "foreign_word"
	default:
		return "noun"
	}
}

// kiwiConfidence assigns confidence based on Kiwi POS tag.
// NNP is more likely a true entity than NNG.
func kiwiConfidence(tag string) float64 {
	switch tag {
	case "NNP":
		return 0.7
	case "NNG":
		return 0.5
	case "SL":
		return 0.4
	default:
		return 0.3
	}
}
