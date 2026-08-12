package slack

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/model"
	"github.com/hyuncello/kg/internal/store"
)

// ImageAltConfig holds configuration for image alt text generation.
type ImageAltConfig struct {
	// LLMEndpoint is the vision API endpoint (e.g. https://llm.arobot4all.dev/v1/chat/completions)
	LLMEndpoint string
	// LLMAPIKey is the API key for the LLM
	LLMAPIKey string
	// LLMModel is the model name (e.g. GLM-5.2-Max)
	LLMModel string
	// MaxImages limits the number of images to process per run (0 = unlimited)
	MaxImages int
	// TempDir is where downloaded images are temporarily stored
	TempDir string
}

// ImageAltResult holds the result of an image alt generation run.
type ImageAltResult struct {
	FilesProcessed int
	AltGenerated   int
	NodesUpserted  int
	EdgesUpserted  int
	Errors         int
}

// ImageAltIngester processes Slack image files: downloads, generates alt text via vision LLM,
// and inserts the results into the KG.
type ImageAltIngester struct {
	client     *Client
	graphStore store.GraphStore
	config     ImageAltConfig
}

// NewImageAltIngester creates a new image alt ingester.
func NewImageAltIngester(client *Client, gs store.GraphStore, config ImageAltConfig) *ImageAltIngester {
	if config.TempDir == "" {
		config.TempDir = filepath.Join(os.TempDir(), "slack_images")
	}
	return &ImageAltIngester{
		client:     client,
		graphStore: gs,
		config:     config,
	}
}

// Run processes image files from Slack, generates alt text, and inserts into KG.
// If maxFiles > 0, only processes that many files.
// If since > 0, only processes files created after that Unix timestamp.
func (ia *ImageAltIngester) Run(ctx context.Context, maxFiles int, since int64) (*ImageAltResult, error) {
	result := &ImageAltResult{}

	// Ensure temp dir exists
	os.MkdirAll(ia.config.TempDir, 0755)

	// 1. Fetch image files from Slack
	page := 1
	processed := 0
	for {
		if maxFiles > 0 && processed >= maxFiles {
			break
		}

		limit := 20
		if maxFiles > 0 && processed+limit > maxFiles {
			limit = maxFiles - processed
		}

		resp, err := ia.client.GetFiles(ctx, "images", limit, page, "")
		if err != nil {
			return result, fmt.Errorf("get files page %d: %w", page, err)
		}

		log.Printf("[slack-image] Page %d: %d files (total: %d)", page, len(resp.Files), resp.Paging.Total)

		for _, f := range resp.Files {
			if maxFiles > 0 && processed >= maxFiles {
				break
			}

			// Skip files older than 'since' timestamp
			if since > 0 && f.Created < since {
				processed++
				continue
			}

			// Skip non-image files
			if !strings.HasPrefix(f.Mimetype, "image/") {
				processed++
				continue
			}

			// Check if already indexed in KG
			fileNodeID := nodeID("file", f.ID)
			if existing, _ := ia.graphStore.GetNode(fileNodeID); existing != nil {
				processed++
				continue
			}

			// Process the file
			if err := ia.processFile(ctx, f); err != nil {
				log.Printf("[slack-image] Error processing %s: %v", f.ID, err)
				result.Errors++
			} else {
				result.AltGenerated++
				result.NodesUpserted++
				result.EdgesUpserted += 2 // uploaded_by + uploaded_in
			}
			processed++
			result.FilesProcessed++
		}

		if page >= resp.Paging.Pages || resp.Paging.Pages == 0 {
			break
		}
		page++
	}

	log.Printf("[slack-image] Done: %d processed, %d alt generated, %d errors",
		result.FilesProcessed, result.AltGenerated, result.Errors)

	return result, nil
}

// processFile handles a single image file: get info, download, generate alt, insert into KG.
func (ia *ImageAltIngester) processFile(ctx context.Context, f File) error {
	// 1. Get detailed file info (includes shares for message context)
	info, err := ia.client.GetFileInfo(ctx, f.ID)
	if err != nil {
		return fmt.Errorf("get file info: %w", err)
	}

	// 2. Extract message context from shares
	info.MessageCtx = ia.extractMessageContext(info)
	info.AltText = info.Title // fallback

	// 3. Download image
	downloadURL := info.URLDownload
	if downloadURL == "" {
		downloadURL = info.URLPrivate
	}
	if downloadURL == "" {
		return fmt.Errorf("no download URL for file %s", f.ID)
	}

	imgData, err := ia.client.DownloadFile(ctx, downloadURL)
	if err != nil {
		return fmt.Errorf("download file: %w", err)
	}

	// 4. Generate alt text via vision LLM
	altText, err := ia.generateAltText(ctx, imgData, info)
	if err != nil {
		log.Printf("[slack-image] Alt generation failed for %s, using fallback: %v", f.ID, err)
		// Use fallback: name + context
		altText = info.Name
		if info.MessageCtx != "" {
			altText = altText + " (context: " + info.MessageCtx + ")"
		}
	}
	info.AltText = altText

	// 5. Map to KG node and edges
	node := MapFileToNode(*info)
	edges := MapFileToEdges(*info)

	// 6. Insert into KG
	if _, err := ia.graphStore.UpsertNode(&node); err != nil {
		return fmt.Errorf("upsert node: %w", err)
	}
	for _, edge := range edges {
		if _, err := ia.graphStore.UpsertEdge(&edge); err != nil {
			log.Printf("[slack-image] Edge upsert failed: %v", err)
		}
	}

	// 7. Also create a chunk for vector search (alt text as searchable content)
	chunk := model.Chunk{
		ChunkID:     fmt.Sprintf("alt-%s", f.ID),
		SourceNodeID: node.NodeID,
		Source:      "slack",
		SourceURI:   fmt.Sprintf("slack://file/%s", f.ID),
		Content:     altText,
		CreatedAt:   time.Now().Unix(),
		DocID:       fmt.Sprintf("slack-file-%s", f.ID),
		ChunkIndex:  0,
	}
	_ = chunk // TODO: embed and insert into VDB when vector store is available

	log.Printf("[slack-image] Indexed %s: %s", f.ID, truncate(altText, 80))
	return nil
}

// extractMessageContext extracts message text from file shares for context.
func (ia *ImageAltIngester) extractMessageContext(f *File) string {
	var parts []string
	if f.InitialComment != "" {
		parts = append(parts, f.InitialComment)
	}
	if f.Title != "" && f.Title != f.Name {
		parts = append(parts, f.Title)
	}
	return strings.Join(parts, " | ")
}

// generateAltText calls a vision LLM to generate a description of the image.
// Uses the LLM endpoint configured in ImageAltConfig.
func (ia *ImageAltIngester) generateAltText(ctx context.Context, imgData []byte, f *File) (string, error) {
	if ia.config.LLMEndpoint == "" || ia.config.LLMAPIKey == "" {
		return "", fmt.Errorf("LLM not configured")
	}

	// Encode image as base64
	b64Data := base64.StdEncoding.EncodeToString(imgData)
	mime := f.Mimetype
	if mime == "" {
		mime = "image/png"
	}

	prompt := "이 이미지를 간결하게 설명해줘. 무엇이 보이는지 한두 문장으로."
	if f.MessageCtx != "" {
		prompt = fmt.Sprintf("이 이미지를 간결하게 설명해줘. 주변 메시지 맥락: %s. 한두 문장으로.", f.MessageCtx)
	}

	// Build OpenAI-compatible vision request
	reqBody := map[string]interface{}{
		"model": ia.config.LLMModel,
		"max_tokens": 300,
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": prompt,
					},
					{
						"type": "image_url",
						"image_url": map[string]string{
							"url": fmt.Sprintf("data:%s;base64,%s", mime, b64Data),
						},
					},
				},
			},
		},
	}

	jsonBody, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, "POST", ia.config.LLMEndpoint, bytes.NewReader(jsonBody))
	if err != nil {
		return "", fmt.Errorf("create LLM request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ia.config.LLMAPIKey)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("LLM request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("LLM error %d: %s", resp.StatusCode, string(body[:min(200, len(body))]))
	}

	var llmResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&llmResp); err != nil {
		return "", fmt.Errorf("parse LLM response: %w", err)
	}

	if len(llmResp.Choices) == 0 {
		return "", fmt.Errorf("LLM returned no choices")
	}

	return strings.TrimSpace(llmResp.Choices[0].Message.Content), nil
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
