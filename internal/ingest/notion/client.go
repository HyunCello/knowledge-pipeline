package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	notionAPIURL    = "https://api.notion.com/v1"
	notionVersion   = "2022-06-28"
	notionPageSize  = 100
	notionTimeout   = 30 * time.Second
	notionMaxRetry  = 5
	notionInitBack  = 1 * time.Second
	notionRateLimit = 3 // requests per second
)

// NotionClient is a REST API client for Notion.
type NotionClient struct {
	apiKey     string
	httpClient *http.Client
}

// NewNotionClient creates a new Notion API client.
func NewNotionClient(apiKey string) *NotionClient {
	return &NotionClient{
		apiKey: apiKey,
		httpClient: &http.Client{
			Timeout: notionTimeout,
		},
	}
}

// doRequest performs a REST request with retry and rate-limit handling.
func (c *NotionClient) doRequest(ctx context.Context, method, path string, body interface{}) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < notionMaxRetry; attempt++ {
		if attempt > 0 {
			backoff := notionInitBack * time.Duration(math.Pow(2, float64(attempt-1)))
			log.Printf("[notion] Retrying in %v (attempt %d/%d)", backoff, attempt+1, notionMaxRetry)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}

			// Rate limit: 3 req/s
			time.Sleep(time.Second / time.Duration(notionRateLimit))
		}

		// Re-create reader for retries
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		} else {
			reader = nil
		}

		req, err := http.NewRequestWithContext(ctx, method, notionAPIURL+path, reader)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Notion-Version", notionVersion)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("http request: %w", err)
			continue
		}

		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("read response: %w", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("rate limited (429)")
			continue
		}

		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(respBody))
			continue
		}

		return respBody, nil
	}

	return nil, fmt.Errorf("after %d retries: %w", notionMaxRetry, lastErr)
}

// --- Notion data types ---

// NotionPage represents a Notion page (database item).
type NotionPage struct {
	ID          string                 `json:"id"`
	CreatedTime string                 `json:"created_time"`
	UpdatedTime string                 `json:"last_edited_time"`
	URL         string                 `json:"url"`
	Properties  map[string]NotionProp  `json:"properties"`
	Parent      NotionParent           `json:"parent"`
	Archived    bool                   `json:"archived"`
}

// NotionParent represents a page parent (database or page).
type NotionParent struct {
	Type       string `json:"type"`
	DatabaseID string `json:"database_id"`
	PageID     string `json:"page_id"`
}

// NotionProp represents a Notion property value (polymorphic).
type NotionProp struct {
	Type    string           `json:"type"`
	ID      string           `json:"id"`
	Title   []NotionRichText `json:"title"`
	RichText []NotionRichText `json:"rich_text"`
	Select  *NotionSelect    `json:"select"`
	Number  *float64         `json:"number"`
	Date    *NotionDate      `json:"date"`
	People  []NotionPerson   `json:"people"`
	Relation []NotionRelationRef `json:"relation"`
	URL     string           `json:"url"`
	Checkbox bool           `json:"checkbox"`
	Status  *NotionStatus    `json:"status"`
}

// NotionRichText represents a rich text segment.
type NotionRichText struct {
	Type      string `json:"type"`
	PlainText string `json:"plain_text"`
}

// NotionSelect represents a select property.
type NotionSelect struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// NotionDate represents a date property.
type NotionDate struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// NotionPerson represents a person property.
type NotionPerson struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// NotionRelationRef represents a relation property reference.
type NotionRelationRef struct {
	ID string `json:"id"`
}

// NotionStatus represents a status property.
type NotionStatus struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// NotionBlock represents a Notion block (content element).
type NotionBlock struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	HasChildren bool              `json:"has_children"`
	// Dynamic content fields — Notion returns block text under a key matching the type
	RichText    []NotionRichText  `json:"rich_text,omitempty"`
	Caption     []NotionRichText  `json:"caption,omitempty"`
	PlainText   string            `json:"plain_text,omitempty"`
}

// NotionDatabase represents a Notion database.
type NotionDatabase struct {
	ID         string                 `json:"id"`
	Title      []NotionRichText       `json:"title"`
	Properties map[string]interface{} `json:"properties"`
	URL        string                 `json:"url"`
}

// --- API response types ---

// NotionQueryResponse is the response from querying a database.
type NotionQueryResponse struct {
	Results    []NotionPage `json:"results"`
	HasMore    bool         `json:"has_more"`
	NextCursor string       `json:"next_cursor"`
}

// NotionBlocksResponse is the response from listing blocks.
type NotionBlocksResponse struct {
	Results    []NotionBlock `json:"results"`
	HasMore    bool          `json:"has_more"`
	NextCursor string        `json:"next_cursor"`
}

// NotionSearchResponse is the response from searching.
type NotionSearchResponse struct {
	Results    []NotionPage `json:"results"`
	HasMore    bool         `json:"has_more"`
	NextCursor string       `json:"next_cursor"`
}

// --- Client methods ---



// stripNotionID removes hyphens from a Notion ID to match the API URL format.
func stripNotionID(id string) string {
	return strings.ReplaceAll(id, "-", "")
}

// QueryDatabase queries a Notion database for pages with pagination.
func (c *NotionClient) QueryDatabase(ctx context.Context, databaseID string, limit int) ([]NotionPage, error) {
	var all []NotionPage
	var cursor *string
	fetched := 0

	for {
		pageSize := notionPageSize
		if limit > 0 && fetched+pageSize > limit {
			pageSize = limit - fetched
			if pageSize <= 0 {
				break
			}
		}

		body := map[string]interface{}{
			"page_size": pageSize,
		}
		if cursor != nil {
			body["start_cursor"] = *cursor
		}

		path := fmt.Sprintf("/databases/%s/query", stripNotionID(databaseID))
		respBody, err := c.doRequest(ctx, "POST", path, body)
		if err != nil {
			return nil, fmt.Errorf("query database %s: %w", databaseID, err)
		}

		var result NotionQueryResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse query response: %w", err)
		}

		all = append(all, result.Results...)
		fetched += len(result.Results)
		log.Printf("[notion] Fetched %d pages from DB %s (total: %d)", len(result.Results), databaseID[:8]+"...", len(all))

		if !result.HasMore {
			break
		}
		if limit > 0 && fetched >= limit {
			break
		}
		cursor = &result.NextCursor
	}

	return all, nil
}

// GetPage retrieves a single Notion page by ID.
func (c *NotionClient) GetPage(ctx context.Context, pageID string) (*NotionPage, error) {
	path := fmt.Sprintf("/pages/%s", stripNotionID(pageID))
	respBody, err := c.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("get page %s: %w", pageID, err)
	}

	var page NotionPage
	if err := json.Unmarshal(respBody, &page); err != nil {
		return nil, fmt.Errorf("parse page response: %w", err)
	}
	return &page, nil
}

// GetBlockChildren retrieves child blocks of a block/page with pagination.
func (c *NotionClient) GetBlockChildren(ctx context.Context, blockID string, limit int) ([]NotionBlock, error) {
	var all []NotionBlock
	var cursor *string
	fetched := 0

	for {
		pageSize := notionPageSize
		if limit > 0 && fetched+pageSize > limit {
			pageSize = limit - fetched
			if pageSize <= 0 {
				break
			}
		}

		path := fmt.Sprintf("/blocks/%s/children?page_size=%d", stripNotionID(blockID), pageSize)
		if cursor != nil {
			path += "&start_cursor=" + *cursor
		}

		respBody, err := c.doRequest(ctx, "GET", path, nil)
		if err != nil {
			return nil, fmt.Errorf("get block children %s: %w", blockID, err)
		}

		var result NotionBlocksResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse blocks response: %w", err)
		}

		all = append(all, result.Results...)
		fetched += len(result.Results)

		if !result.HasMore {
			break
		}
		if limit > 0 && fetched >= limit {
			break
		}
		cursor = &result.NextCursor
	}

	return all, nil
}

// Search performs a global search in Notion.
func (c *NotionClient) Search(ctx context.Context, query string, limit int) ([]NotionPage, error) {
	var all []NotionPage
	var cursor *string
	fetched := 0

	for {
		pageSize := notionPageSize
		if limit > 0 && fetched+pageSize > limit {
			pageSize = limit - fetched
			if pageSize <= 0 {
				break
			}
		}

		body := map[string]interface{}{
			"query":     query,
			"page_size": pageSize,
		}
		if cursor != nil {
			body["start_cursor"] = *cursor
		}

		respBody, err := c.doRequest(ctx, "POST", "/search", body)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}

		var result NotionSearchResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse search response: %w", err)
		}

		all = append(all, result.Results...)
		fetched += len(result.Results)

		if !result.HasMore {
			break
		}
		if limit > 0 && fetched >= limit {
			break
		}
		cursor = &result.NextCursor
	}

	return all, nil
}
