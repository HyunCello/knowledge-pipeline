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

// GlinerExtractor extracts entities via GLiNER HTTP server (tier 1).
// POST /predict → {entities: [{text, label, score, start, end}]}
// On connection failure, attempts lazy start via launchd and retries.
type GlinerExtractor struct {
	baseURL    string
	labels     []string
	threshold  float64
	httpClient *http.Client
	manager    *ServerManager
}

type glinerOptions struct {
	Labels     []string
	Threshold  float64
	LazyStart  bool
}

// GlinerOption configures GlinerExtractor.
type GlinerOption func(*glinerOptions)

func WithLabels(labels []string) GlinerOption {
	return func(o *glinerOptions) { o.Labels = labels }
}

func WithThreshold(t float64) GlinerOption {
	return func(o *glinerOptions) { o.Threshold = t }
}

// WithLazyStart enables or disables lazy server start on connection failure.
// Default: true. Set false for tests.
func WithLazyStart(enabled bool) GlinerOption {
	return func(o *glinerOptions) { o.LazyStart = enabled }
}

// NewGlinerExtractor creates a GLiNER HTTP client.
// baseURL defaults to "http://localhost:9999".
// Lazy start is enabled by default; use WithLazyStart(false) for tests.
func NewGlinerExtractor(baseURL string, opts ...GlinerOption) *GlinerExtractor {
	cfg := glinerOptions{
		Labels:    []string{"person", "organization", "tech", "concept"},
		Threshold: 0.5,
		LazyStart: true,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if baseURL == "" {
		baseURL = "http://localhost:9999"
	}
	e := &GlinerExtractor{
		baseURL:   baseURL,
		labels:    cfg.Labels,
		threshold: cfg.Threshold,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
	// Lazy start via launchd (disabled for tests)
	if cfg.LazyStart {
		e.manager = NewServerManager(ServerConfig{
			Name:     "gliner",
			BaseURL:  baseURL,
			StartCmd: "launchctl kickstart gui/$(id -u)/com.hyuncello.gliner-server",
			MaxWait:  60 * time.Second,
		})
	}
	return e
}

func (e *GlinerExtractor) Name() string { return "gliner" }

func (e *GlinerExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "gliner"}, nil
	}

	result, err := e.doExtract(text)
	if err == nil {
		return result, nil
	}

	// Connection failure — try lazy start
	if e.manager != nil {
		log.Printf("[gliner] connection failed: %v — attempting lazy start", err)
		if startErr := e.manager.EnsureRunning(context.Background()); startErr != nil {
			return nil, fmt.Errorf("gliner lazy start failed: %w (original error: %v)", startErr, err)
		}
		// Retry once after server is up
		return e.doExtract(text)
	}

	return nil, err
}

func (e *GlinerExtractor) doExtract(text string) (*ExtractResult, error) {
	reqBody := map[string]any{
		"text":      text,
		"labels":   e.labels,
		"threshold": e.threshold,
	}
	body, _ := json.Marshal(reqBody)

	req, err := http.NewRequest("POST", e.baseURL+"/predict", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("gliner request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gliner call %s: %w", e.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("gliner HTTP %d: %s", resp.StatusCode, string(respBody[:min(len(respBody), 200)]))
	}

	var data struct {
		Entities []struct {
			Text  string  `json:"text"`
			Label string  `json:"label"`
			Score float64 `json:"score"`
			Start int     `json:"start"`
			End   int     `json:"end"`
		} `json:"entities"`
		ElapsedMs float64 `json:"elapsed_ms"`
		Error     string  `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("gliner decode: %w", err)
	}
	if data.Error != "" {
		return nil, fmt.Errorf("gliner error: %s", data.Error)
	}

	entities := make([]Entity, 0, len(data.Entities))
	seen := make(map[string]bool)
	for _, e := range data.Entities {
		if seen[e.Text] {
			continue
		}
		seen[e.Text] = true
		entities = append(entities, Entity{
			Name:       e.Text,
			Type:       normalizeLabel(e.Label),
			Source:     "gliner",
			Confidence: e.Score,
			Tier:       1,
		})
	}

	return &ExtractResult{
		Entities: entities,
		Method:   "gliner",
		Count:    len(entities),
	}, nil
}

// normalizeLabel maps GLiNER label variations to canonical types.
func normalizeLabel(label string) string {
	switch label {
	case "person":
		return "person"
	case "organization", "org":
		return "organization"
	case "tech", "technology":
		return "tech"
	case "concept":
		return "concept"
	case "location", "place":
		return "location"
	case "event":
		return "event"
	default:
		return label
	}
}
