package reindex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// EmbedBatchClient handles batch embedding API calls with retry and rate limiting.
type EmbedBatchClient struct {
	APIBase   string
	APIKey    string
	Model     string
	Dimension int
	Client    *http.Client
	// RateLimitPause is the duration to pause between batches (to avoid rate limits).
	RateLimitPause time.Duration
	// MaxRetries is the maximum number of retries per batch on failure.
	MaxRetries int
}

// NewEmbedBatchClient creates a new embedding batch client.
func NewEmbedBatchClient(apiBase, apiKey, model string, dimension int) *EmbedBatchClient {
	return &EmbedBatchClient{
		APIBase:        apiBase,
		APIKey:         apiKey,
		Model:          model,
		Dimension:      dimension,
		Client:         &http.Client{Timeout: 120 * time.Second},
		RateLimitPause: 500 * time.Millisecond,
		MaxRetries:     3,
	}
}

// embedRequest is the JSON body for the /v1/embeddings endpoint.
type embedRequest struct {
	Input []string `json:"input"`
	Model string   `json:"model"`
}

// embedResponse is the JSON response from the /v1/embeddings endpoint.
type embedResponse struct {
	Data []embedData `json:"data"`
}

type embedData struct {
	Embedding []float32 `json:"embedding"`
	Index     int       `json:"index"`
}

// EmbedBatch sends a batch of texts to the embedding API and returns embeddings.
// It retries on transient errors with exponential backoff.
func (c *EmbedBatchClient) EmbedBatch(texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	reqBody := embedRequest{
		Input: texts,
		Model: c.Model,
	}
	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal embed request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt*attempt) * time.Second
			fmt.Printf("  retry %d/%d after %v...\n", attempt, c.MaxRetries, backoff)
			time.Sleep(backoff)
		}

		result, err := c.doEmbed(jsonBody)
		if err != nil {
			lastErr = err
			// If it's a rate limit error, wait longer
			if isRateLimitError(err) {
				time.Sleep(5 * time.Second)
				continue
			}
			continue
		}
		return result, nil
	}

	return nil, fmt.Errorf("embed batch failed after %d retries: %w", c.MaxRetries, lastErr)
}

// EmbedAll embeds all texts in batches of batchSize, calling progress after each batch.
func (c *EmbedBatchClient) EmbedAll(texts []string, batchSize int, progress func(batchDone, totalBatches int)) ([][]float32, error) {
	totalBatches := (len(texts) + batchSize - 1) / batchSize
	allEmbeddings := make([][]float32, len(texts))

	for i := 0; i < len(texts); i += batchSize {
		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}

		batch := texts[i:end]
		embeddings, err := c.EmbedBatch(batch)
		if err != nil {
			return nil, fmt.Errorf("embed batch %d-%d: %w", i, end, err)
		}

		// Place embeddings at correct indices
		for j, emb := range embeddings {
			allEmbeddings[i+j] = emb
		}

		batchDone := (i + batchSize) / batchSize
		if batchDone > totalBatches {
			batchDone = totalBatches
		}
		if progress != nil {
			progress(batchDone, totalBatches)
		}

		// Rate limit pause between batches
		if i+batchSize < len(texts) {
			time.Sleep(c.RateLimitPause)
		}
	}

	return allEmbeddings, nil
}

func (c *EmbedBatchClient) doEmbed(jsonBody []byte) ([][]float32, error) {
	url := c.APIBase + "/embeddings"
	req, err := http.NewRequest("POST", url, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, fmt.Errorf("create embed request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed API call: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read embed response: %w", err)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &rateLimitError{StatusCode: resp.StatusCode, Body: string(body)}
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed API error %d: %s", resp.StatusCode, string(body))
	}

	var embedResp embedResponse
	if err := json.Unmarshal(body, &embedResp); err != nil {
		return nil, fmt.Errorf("parse embed response: %w", err)
	}

	result := make([][]float32, len(embedResp.Data))
	for _, d := range embedResp.Data {
		if d.Index < len(result) {
			result[d.Index] = d.Embedding
		}
	}
	return result, nil
}

// rateLimitError indicates a 429 Too Many Requests response.
type rateLimitError struct {
	StatusCode int
	Body       string
}

func (e *rateLimitError) Error() string {
	return fmt.Sprintf("rate limited (HTTP %d): %s", e.StatusCode, e.Body)
}

func isRateLimitError(err error) bool {
	_, ok := err.(*rateLimitError)
	return ok
}
