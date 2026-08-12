package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"
)

const (
	slackAPIURL     = "https://slack.com/api/"
	slackTimeout    = 30 * time.Second
	slackMaxRetry   = 5
	slackInitBackoff = 1 * time.Second
	slackPageSize   = 200
)

// Client is a REST API client for Slack Web API.
// Includes a self-throttle to stay under Slack Tier 3 rate limits (~50 req/min).
type Client struct {
	apiToken   string
	httpClient *http.Client
	throttle   *time.Ticker
}

// NewClient creates a new Slack API client.
func NewClient(apiToken string) *Client {
	// 1.2s per request = ~50 req/min, just under Slack Tier 3 limit
	return &Client{
		apiToken: apiToken,
		httpClient: &http.Client{
			Timeout: slackTimeout,
		},
		throttle: time.NewTicker(1200 * time.Millisecond),
	}
}

// doRequest performs a Slack Web API request with retry and 429 Retry-After handling.
// Self-throttles to ~50 req/min to avoid hitting 429.
func (c *Client) doRequest(ctx context.Context, method, path string, body interface{}) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < slackMaxRetry; attempt++ {
		// Self-throttle: wait for ticker before each request
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.throttle.C:
		}

		if attempt > 0 {
			backoff := slackInitBackoff * time.Duration(math.Pow(2, float64(attempt-1)))
			log.Printf("[slack] Retrying in %v (attempt %d/%d)", backoff, attempt+1, slackMaxRetry)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}

		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}

		req, err := http.NewRequestWithContext(ctx, method, slackAPIURL+path, reader)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.apiToken)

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

		// Handle 429 with Retry-After header
		if resp.StatusCode == http.StatusTooManyRequests {
			retryAfter := resp.Header.Get("Retry-After")
			if retryAfter != "" {
				seconds, parseErr := strconv.Atoi(retryAfter)
				if parseErr == nil && seconds > 0 {
					waitDuration := time.Duration(seconds) * time.Second
					log.Printf("[slack] Rate limited (429), Retry-After: %vs", seconds)
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(waitDuration):
					}
				}
			}
			lastErr = fmt.Errorf("rate limited (429)")
			continue
		}

		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(respBody))
			continue
		}

		return respBody, nil
	}

	return nil, fmt.Errorf("after %d retries: %w", slackMaxRetry, lastErr)
}

// --- Slack data types ---

// AuthTestResponse is the response from auth.test.
type AuthTestResponse struct {
	OK    bool   `json:"ok"`
	URL   string `json:"url"`
	Team  string `json:"team"`
	User  string `json:"user"`
	UserID string `json:"user_id"`
	Error string `json:"error,omitempty"`
}

// Channel represents a Slack channel or DM conversation.
type Channel struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	IsChannel   bool        `json:"is_channel"`
	IsPrivate   bool        `json:"is_private"`
	IsIM        bool        `json:"is_im"`
	IsMPIM      bool        `json:"is_mpim"`
	IsGroup     bool        `json:"is_group"`
	User        string      `json:"user"`       // for DMs: the other user's ID
	Created     json.Number `json:"created"`
	NumMembers  int         `json:"num_members"`
}

// Message represents a Slack message.
type Message struct {
	Type         string                `json:"type"`
	SubType      string                `json:"subtype"`
	Text         string                `json:"text"`
	User         string                `json:"user"`
	UserName     string                `json:"username"`
	BotID        string                `json:"bot_id"`
	Channel       string                `json:"channel"`
	TS           string                `json:"ts"`
	ThreadTS     string                `json:"thread_ts"`
	ParentUserID string                `json:"parent_user_id"`
	Blocks       []Block          `json:"blocks"`
	Attachments  []Attachment     `json:"attachments"`
	Reactions    []Reaction       `json:"reactions"`
}

// Block represents a Slack message block.
type Block struct {
	Type     string         `json:"type"`
	Elements []Element `json:"elements"`
}

// Element represents a Slack block element.
// Text can be a string or a nested object (Slack Block Kit rich_text elements),
// so we use json.RawMessage to avoid unmarshal errors.
type Element struct {
	Type string          `json:"type"`
	Text json.RawMessage `json:"text"`
}

// Attachment represents a Slack message attachment.
type Attachment struct {
	Title     string `json:"title"`
	Text      string `json:"text"`
	Fallback  string `json:"fallback"`
}

// Reaction represents a Slack message reaction.
type Reaction struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Users []string `json:"users"`
}

// User represents a Slack user.
type User struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	RealName    string            `json:"real_name"`
	DisplayName string            `json:"display_name"`
	IsBot       bool              `json:"is_bot"`
	Profile     UserProfile  `json:"profile"`
	Deleted     bool              `json:"deleted"`
}

// UserProfile represents a Slack user profile.
type UserProfile struct {
	DisplayName24 string `json:"display_name"`
	Image48       string `json:"image_48"`
}

// HistoryResponse is the response from conversations.history.
type HistoryResponse struct {
	OK       bool           `json:"ok"`
	Messages []Message `json:"messages"`
	HasMore  bool           `json:"has_more"`
	ResponseMetadata ResponseMetadata `json:"response_metadata"`
	Error   string         `json:"error,omitempty"`
}

// ResponseMetadata holds pagination cursor.
type ResponseMetadata struct {
	NextCursor string `json:"next_cursor"`
}

// ConversationsListResponse is the response from conversations.list.
type ConversationsListResponse struct {
	OK       bool           `json:"ok"`
	Channels []Channel `json:"channels"`
	ResponseMetadata ResponseMetadata `json:"response_metadata"`
	Error   string         `json:"error,omitempty"`
}

// ConversationsRepliesResponse is the response from conversations.replies.
type ConversationsRepliesResponse struct {
	OK       bool           `json:"ok"`
	Messages []Message `json:"messages"`
	HasMore  bool           `json:"has_more"`
	ResponseMetadata ResponseMetadata `json:"response_metadata"`
	Error   string         `json:"error,omitempty"`
}

// UsersListResponse is the response from users.list.
type UsersListResponse struct {
	OK       bool         `json:"ok"`
	Members  []User  `json:"members"`
	ResponseMetadata ResponseMetadata `json:"response_metadata"`
	Error   string       `json:"error,omitempty"`
}

// UserInfoResponse is the response from users.info.
type UserInfoResponse struct {
	OK   bool      `json:"ok"`
	User User `json:"user"`
	Error string   `json:"error,omitempty"`
}

// --- Client methods ---

// AuthTest validates the API token and returns workspace info.
func (c *Client) AuthTest(ctx context.Context) (*AuthTestResponse, error) {
	respBody, err := c.doRequest(ctx, "GET", "auth.test", nil)
	if err != nil {
		return nil, fmt.Errorf("auth.test: %w", err)
	}

	var result AuthTestResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse auth.test response: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("auth.test failed: %s", result.Error)
	}
	return &result, nil
}

// GetChannels fetches channels (conversations) with cursor pagination.
// types: comma-separated channel types (e.g. "public_channel,private_channel")
// limit: per-page limit (0 = default slackPageSize)
func (c *Client) GetChannels(ctx context.Context, types string, limit int) ([]Channel, error) {
	if types == "" {
		types = "public_channel,private_channel"
	}
	if limit <= 0 {
		limit = slackPageSize
	}

	var all []Channel
	cursor := ""

	for {
		path := fmt.Sprintf("conversations.list?types=%s&limit=%d", types, limit)
		if cursor != "" {
			path += "&cursor=" + cursor
		}

		respBody, err := c.doRequest(ctx, "GET", path, nil)
		if err != nil {
			return nil, fmt.Errorf("conversations.list: %w", err)
		}

		var result ConversationsListResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse conversations.list response: %w", err)
		}
		if !result.OK {
			return nil, fmt.Errorf("conversations.list failed: %s", result.Error)
		}

		all = append(all, result.Channels...)
		log.Printf("[slack] Fetched %d channels (total: %d)", len(result.Channels), len(all))

		if result.ResponseMetadata.NextCursor == "" {
			break
		}
		cursor = result.ResponseMetadata.NextCursor
	}

	return all, nil
}

// GetChannelHistory fetches a single page of messages from conversations.history.
// oldest: only return messages after this timestamp (empty = no filter).
func (c *Client) GetChannelHistory(ctx context.Context, channelID string, limit int, cursor string, oldest string) (*HistoryResponse, error) {
	if limit <= 0 {
		limit = slackPageSize
	}

	path := fmt.Sprintf("conversations.history?channel=%s&limit=%d", channelID, limit)
	if cursor != "" {
		path += "&cursor=" + cursor
	}
	if oldest != "" {
		path += "&oldest=" + oldest
	}

	respBody, err := c.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("conversations.history: %w", err)
	}

	var result HistoryResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse conversations.history response: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("conversations.history failed: %s", result.Error)
	}
	return &result, nil
}

// GetAllChannelHistory fetches all messages for a channel with automatic cursor pagination.
// oldest: only return messages after this timestamp (empty = no filter).
// limit: total message limit (0 = unlimited)
func (c *Client) GetAllChannelHistory(ctx context.Context, channelID string, limit int, oldest string) ([]Message, error) {
	var all []Message
	cursor := ""
	fetched := 0

	for {
		pageLimit := slackPageSize
		if limit > 0 && fetched+pageLimit > limit {
			pageLimit = limit - fetched
			if pageLimit <= 0 {
				break
			}
		}

		resp, err := c.GetChannelHistory(ctx, channelID, pageLimit, cursor, oldest)
		if err != nil {
			return nil, fmt.Errorf("get channel history %s: %w", channelID, err)
		}

		all = append(all, resp.Messages...)
		fetched += len(resp.Messages)
		log.Printf("[slack] Fetched %d messages from channel %s (total: %d)", len(resp.Messages), channelID, len(all))

		if !resp.HasMore || resp.ResponseMetadata.NextCursor == "" {
			break
		}
		if limit > 0 && fetched >= limit {
			break
		}
		cursor = resp.ResponseMetadata.NextCursor
	}

	return all, nil
}

// GetThreadReplies fetches all replies in a thread.
func (c *Client) GetThreadReplies(ctx context.Context, channelID, threadTS string) ([]Message, error) {
	var all []Message
	cursor := ""

	for {
		path := fmt.Sprintf("conversations.replies?channel=%s&ts=%s&limit=%d", channelID, threadTS, slackPageSize)
		if cursor != "" {
			path += "&cursor=" + cursor
		}

		respBody, err := c.doRequest(ctx, "GET", path, nil)
		if err != nil {
			return nil, fmt.Errorf("conversations.replies: %w", err)
		}

		var result ConversationsRepliesResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse conversations.replies response: %w", err)
		}
		if !result.OK {
			return nil, fmt.Errorf("conversations.replies failed: %s", result.Error)
		}

		all = append(all, result.Messages...)

		if !result.HasMore || result.ResponseMetadata.NextCursor == "" {
			break
		}
		cursor = result.ResponseMetadata.NextCursor
	}

	return all, nil
}

// GetUserInfo fetches a single user's info by ID.
func (c *Client) GetUserInfo(ctx context.Context, userID string) (*User, error) {
	path := fmt.Sprintf("users.info?user=%s", userID)
	respBody, err := c.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("users.info: %w", err)
	}

	var result UserInfoResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse users.info response: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("users.info failed: %s", result.Error)
	}
	return &result.User, nil
}

// GetUsersList fetches all users with cursor pagination.
func (c *Client) GetUsersList(ctx context.Context) ([]User, error) {
	var all []User
	cursor := ""

	for {
		path := fmt.Sprintf("users.list?limit=%d", slackPageSize)
		if cursor != "" {
			path += "&cursor=" + cursor
		}

		respBody, err := c.doRequest(ctx, "GET", path, nil)
		if err != nil {
			return nil, fmt.Errorf("users.list: %w", err)
		}

		var result UsersListResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse users.list response: %w", err)
		}
		if !result.OK {
			return nil, fmt.Errorf("users.list failed: %s", result.Error)
		}

		all = append(all, result.Members...)
		log.Printf("[slack] Fetched %d users (total: %d)", len(result.Members), len(all))

		if result.ResponseMetadata.NextCursor == "" {
			break
		}
		cursor = result.ResponseMetadata.NextCursor
	}

	return all, nil
}

// --- File methods ---

// FilesListResponse is the response from files.list.
type FilesListResponse struct {
	OK       bool   `json:"ok"`
	Files    []File `json:"files"`
	Paging   struct {
		Page    int `json:"page"`
		Pages   int `json:"pages"`
		Total   int `json:"total"`
		Count   int `json:"count"`
		PerPage int `json:"per_page"`
	} `json:"paging"`
	Error string `json:"error,omitempty"`
}

// FileInfoResponse is the response from files.info.
type FileInfoResponse struct {
	OK   bool   `json:"ok"`
	File File   `json:"file"`
	Error string `json:"error,omitempty"`
}

// GetFiles fetches files with pagination.
// types: comma-separated file types (e.g. "images", "pdfs", "gdocs")
// limit: max files per page (0 = default 20)
// page: page number (1-based)
// channel: filter by channel ID (empty = all)
func (c *Client) GetFiles(ctx context.Context, types string, limit int, page int, channel string) (*FilesListResponse, error) {
	if limit <= 0 {
		limit = 20
	}
	if page <= 0 {
		page = 1
	}

	path := fmt.Sprintf("files.list?limit=%d&page=%d", limit, page)
	if types != "" {
		path += "&types=" + types
	}
	if channel != "" {
		path += "&channel=" + channel
	}

	respBody, err := c.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("files.list: %w", err)
	}

	var result FilesListResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse files.list response: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("files.list failed: %s", result.Error)
	}
	return &result, nil
}

// GetFileInfo fetches detailed info for a single file, including shares.
func (c *Client) GetFileInfo(ctx context.Context, fileID string) (*File, error) {
	path := fmt.Sprintf("files.info?file=%s", fileID)
	respBody, err := c.doRequest(ctx, "GET", path, nil)
	if err != nil {
		return nil, fmt.Errorf("files.info: %w", err)
	}

	var result FileInfoResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse files.info response: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("files.info failed: %s", result.Error)
	}
	return &result.File, nil
}

// DownloadFile downloads a file from a private URL with authentication.
// Returns the file content as bytes.
func (c *Client) DownloadFile(ctx context.Context, downloadURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", downloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create download request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: status %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}
