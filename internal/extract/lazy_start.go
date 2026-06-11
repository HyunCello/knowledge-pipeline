package extract

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"time"
)

// ServerManager manages the lifecycle of a Python NER server.
// On first request, if the server is down, it starts the server via subprocess
// (launchd), polls /health until ready, then retries the original request.
type ServerManager struct {
	name      string        // e.g. "gliner", "kiwi"
	baseURL   string        // e.g. "http://localhost:9999"
	healthURL string        // e.g. "http://localhost:9999/health"
	startCmd  string        // launchctl command to start the server
	maxWait   time.Duration // maximum time to wait for server to become healthy
	client    *http.Client
}

// ServerConfig configures a ServerManager.
type ServerConfig struct {
	Name      string
	BaseURL   string
	StartCmd  string        // e.g. "launchctl kickstart gui/$(id -u)/com.hyuncello.gliner-server"
	MaxWait   time.Duration // default: 60s
	HTTPTimeout time.Duration // default: 30s
}

// NewServerManager creates a lazy-start manager for a Python NER server.
func NewServerManager(cfg ServerConfig) *ServerManager {
	maxWait := cfg.MaxWait
	if maxWait == 0 {
		maxWait = 60 * time.Second
	}
	httpTimeout := cfg.HTTPTimeout
	if httpTimeout == 0 {
		httpTimeout = 30 * time.Second
	}
	return &ServerManager{
		name:      cfg.Name,
		baseURL:   cfg.BaseURL,
		healthURL: cfg.BaseURL + "/health",
		startCmd:  cfg.StartCmd,
		maxWait:   maxWait,
		client:    &http.Client{Timeout: httpTimeout},
	}
}

// EnsureRunning checks if the server is healthy; if not, starts it and waits.
// Returns nil if the server is ready, or an error if it couldn't be started.
func (sm *ServerManager) EnsureRunning(ctx context.Context) error {
	// Fast path: already healthy
	if sm.isHealthy() {
		return nil
	}

	log.Printf("[lazy_start] %s server not responding — starting via: %s", sm.name, sm.startCmd)

	// Start the server via launchd
	cmd := exec.CommandContext(ctx, "sh", "-c", sm.startCmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("lazy_start %s: start command failed: %w (output: %s)", sm.name, err, string(output[:min(len(output), 200)]))
	}

	// Poll /health until ready
	deadline := time.Now().Add(sm.maxWait)
	pollInterval := 500 * time.Millisecond

	for time.Now().Before(deadline) {
		// Check context cancellation
		select {
		case <-ctx.Done():
			return fmt.Errorf("lazy_start %s: cancelled", sm.name)
		default:
		}

		if sm.isHealthy() {
			log.Printf("[lazy_start] %s server ready", sm.name)
			return nil
		}
		time.Sleep(pollInterval)

		// Backoff: 500ms → 1s → 2s
		if pollInterval < 2*time.Second {
			pollInterval = pollInterval * 2
		}
	}

	return fmt.Errorf("lazy_start %s: server did not become healthy within %v", sm.name, sm.maxWait)
}

// isHealthy makes a GET /health request and returns true on 200.
func (sm *ServerManager) isHealthy() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", sm.healthURL, nil)
	if err != nil {
		return false
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// PingHealth is a convenience function that checks a URL for health.
func PingHealth(healthURL string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", healthURL, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}
