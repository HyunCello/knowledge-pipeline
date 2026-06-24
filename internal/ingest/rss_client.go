package ingest

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"
	"gopkg.in/yaml.v3"
)

const (
	rssTimeout       = 30 * time.Second
	rssUserAgent     = "hyuncello-kg/1.0 (RSS ingester)"
	rssMaxFeedBytes  = 10 * 1024 * 1024 // 10 MB safety cap per feed
)

// RSSClient fetches and parses RSS/Atom feeds using gofeed.
// It supports direct URL fetch, local file parsing, OPML feed-list parsing,
// and awesome-devblog YAML feed-list parsing.
type RSSClient struct {
	parser     *gofeed.Parser
	httpClient *http.Client
}

// NewRSSClient creates a new RSSClient.
func NewRSSClient() *RSSClient {
	return &RSSClient{
		parser: gofeed.NewParser(),
		httpClient: &http.Client{
			Timeout: rssTimeout,
		},
	}
}

// FetchFeed downloads and parses an RSS/Atom feed from a URL.
func (c *RSSClient) FetchFeed(ctx context.Context, feedURL string) (*gofeed.Feed, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("User-Agent", rssUserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch feed %s: %w", feedURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("feed %s returned status %d", feedURL, resp.StatusCode)
	}

	// Limit reader to guard against huge feeds
	body := io.LimitReader(resp.Body, rssMaxFeedBytes)
	feed, err := c.parser.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("parse feed %s: %w", feedURL, err)
	}
	return feed, nil
}

// ParseFeedBytes parses an RSS/Atom feed from raw bytes (e.g. from a local file).
func (c *RSSClient) ParseFeedBytes(data []byte) (*gofeed.Feed, error) {
	return c.parser.Parse(strings.NewReader(string(data)))
}

// FetchAllFeeds fetches multiple feeds concurrently with a concurrency limit.
// Returns a map of feedURL → *gofeed.Feed for successful fetches, and a slice of errors.
func (c *RSSClient) FetchAllFeeds(ctx context.Context, feedURLs []string, concurrency int) (map[string]*gofeed.Feed, []error) {
	if concurrency <= 0 {
		concurrency = 5
	}

	results := make(map[string]*gofeed.Feed, len(feedURLs))
	var mu sync.Mutex
	var errs []error

	type job struct {
		url string
	}
	jobs := make(chan job, len(feedURLs))
	for _, u := range feedURLs {
		jobs <- job{url: u}
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				feed, err := c.FetchFeed(ctx, j.url)
				if err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
					continue
				}
				mu.Lock()
				results[j.url] = feed
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	return results, errs
}

// --- OPML parsing ---

// opmlOutline represents a single <outline> element in an OPML file.
type opmlOutline struct {
	XMLName  xml.Name       `xml:"outline"`
	XMLURL   string         `xml:"xmlUrl,attr"`
	HTLMURL  string         `xml:"htmlUrl,attr"`
	Title    string         `xml:"title,attr"`
	Text     string         `xml:"text,attr"`
	Type     string         `xml:"type,attr"`
	Outlines []opmlOutline  `xml:"outline"`
}

// opmlBody is the <body> of an OPML file.
type opmlBody struct {
	XMLName  xml.Name      `xml:"body"`
	Outlines []opmlOutline `xml:"outline"`
}

// opmlDoc is the root <opml> element.
type opmlDoc struct {
	XMLName xml.Name `xml:"opml"`
	Body    opmlBody `xml:"body"`
}

// ParseOPML parses an OPML file (bytes) and returns all feed URLs found
// (recursively walking nested outlines). Only outlines with an xmlUrl are included.
func ParseOPML(data []byte) []string {
	var doc opmlDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	var urls []string
	collectOPMLURLs(doc.Body.Outlines, &urls)
	return urls
}

// collectOPMLURLs recursively walks outlines collecting xmlUrl attributes.
func collectOPMLURLs(outlines []opmlOutline, urls *[]string) {
	for _, o := range outlines {
		if o.XMLURL != "" {
			*urls = append(*urls, o.XMLURL)
		}
		if len(o.Outlines) > 0 {
			collectOPMLURLs(o.Outlines, urls)
		}
	}
}

// FetchOPML downloads an OPML file from a URL and returns the feed URLs.
func (c *RSSClient) FetchOPML(ctx context.Context, opmlURL string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", opmlURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create opml request: %w", err)
	}
	req.Header.Set("User-Agent", rssUserAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch opml %s: %w", opmlURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opml %s returned status %d", opmlURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 50*1024*1024)) // 50 MB cap for OPML
	if err != nil {
		return nil, fmt.Errorf("read opml: %w", err)
	}
	return ParseOPML(data), nil
}

// LoadOPMLFile reads a local OPML file and returns feed URLs.
func LoadOPMLFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read opml file %s: %w", path, err)
	}
	return ParseOPML(data), nil
}

// --- awesome-devblog YAML parsing ---

// devblogEntry represents one entry in the awesome-devblog YAML file.
// The YAML structure is a list of maps with keys like: url, name, rss, twitter, etc.
type devblogEntry struct {
	URL   string `yaml:"url"`
	Name  string `yaml:"name"`
	RSS   string `yaml:"rss"`
	Tag   string `yaml:"tag"`
}

// ParseDevblogYAML parses an awesome-devblog YAML file (bytes) and returns
// the RSS feed URLs (entries with a non-empty "rss" field).
func ParseDevblogYAML(data []byte) []string {
	var entries []devblogEntry
	if err := yaml.Unmarshal(data, &entries); err != nil {
		return nil
	}
	var urls []string
	for _, e := range entries {
		if e.RSS != "" {
			urls = append(urls, e.RSS)
		}
	}
	return urls
}

// FetchDevblogYAML downloads an awesome-devblog YAML file from a URL and returns RSS feed URLs.
func (c *RSSClient) FetchDevblogYAML(ctx context.Context, yamlURL string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", yamlURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create yaml request: %w", err)
	}
	req.Header.Set("User-Agent", rssUserAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch yaml %s: %w", yamlURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("yaml %s returned status %d", yamlURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read yaml: %w", err)
	}
	return ParseDevblogYAML(data), nil
}

// LoadDevblogYAMLFile reads a local awesome-devblog YAML file and returns RSS feed URLs.
func LoadDevblogYAMLFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read yaml file %s: %w", path, err)
	}
	return ParseDevblogYAML(data), nil
}
