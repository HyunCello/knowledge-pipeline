package ingest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// RawStore saves and loads raw source data to/from disk.
// This decouples fetching (API calls) from extraction (NER/LLM),
// so you can re-run extraction without re-fetching.
type RawStore struct {
	baseDir string
}

// NewRawStore creates a RawStore rooted at baseDir (e.g. workspace/raw/).
func NewRawStore(baseDir string) *RawStore {
	return &RawStore{baseDir: baseDir}
}

// SaveSource writes raw data as JSON to <baseDir>/<source>/<timestamp>.json.
// Returns the file path.
func (rs *RawStore) SaveSource(source string, data interface{}) (string, error) {
	dir := filepath.Join(rs.baseDir, source)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("create raw dir: %w", err)
	}

	ts := time.Now().Format("20060102-150405")
	path := filepath.Join(dir, ts+".json")

	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("create raw file: %w", err)
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return "", fmt.Errorf("encode raw data: %w", err)
	}

	return path, nil
}

// LoadSource reads raw JSON data from <baseDir>/<source>/<timestamp>.json.
// If timestamp is empty, loads the most recent file.
// Caller must know the expected type and type-assert.
func (rs *RawStore) LoadSource(source string, timestamp string) (interface{}, error) {
	dir := filepath.Join(rs.baseDir, source)

	if timestamp == "" {
		latest, err := findLatestJSON(dir)
		if err != nil {
			return nil, err
		}
		timestamp = latest
	}

	path := filepath.Join(dir, timestamp)
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open raw file: %w", err)
	}
	defer f.Close()

	var data interface{}
	dec := json.NewDecoder(f)
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("decode raw data: %w", err)
	}

	return data, nil
}

// LoadSourceInto reads raw JSON into a typed struct.
// Example: var data SlackRawData; rs.LoadSourceInto("slack", "", &data)
func (rs *RawStore) LoadSourceInto(source string, timestamp string, target interface{}) error {
	dir := filepath.Join(rs.baseDir, source)

	if timestamp == "" {
		latest, err := findLatestJSON(dir)
		if err != nil {
			return err
		}
		timestamp = latest
	}

	path := filepath.Join(dir, timestamp)
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open raw file: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("decode raw data: %w", err)
	}

	return nil
}

// RawSnapshot is a metadata entry for a saved raw data file.
type RawSnapshot struct {
	Source    string    `json:"source"`
	Filename  string    `json:"filename"`
	SizeBytes int64     `json:"size_bytes"`
	ModTime   time.Time `json:"mod_time"`
}

// ListSources returns all saved raw snapshots for a given source.
// If source is empty, lists all sources.
func (rs *RawStore) ListSources(source string) ([]RawSnapshot, error) {
	if source != "" {
		return rs.listOne(source)
	}

	// List all sources
	entries, err := os.ReadDir(rs.baseDir)
	if err != nil {
		return nil, nil // no dir = no snapshots
	}

	var all []RawSnapshot
	for _, e := range entries {
		if e.IsDir() {
			snapshots, _ := rs.listOne(e.Name())
			all = append(all, snapshots...)
		}
	}
	return all, nil
}

func (rs *RawStore) listOne(source string) ([]RawSnapshot, error) {
	dir := filepath.Join(rs.baseDir, source)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}

	var snapshots []RawSnapshot
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			info, _ := e.Info()
			snapshots = append(snapshots, RawSnapshot{
				Source:    source,
				Filename:  e.Name(),
				SizeBytes: info.Size(),
				ModTime:   info.ModTime(),
			})
		}
	}

	sort.Slice(snapshots, func(i, j int) bool {
		return snapshots[i].Filename > snapshots[j].Filename
	})

	return snapshots, nil
}

func findLatestJSON(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read raw dir: %w", err)
	}

	var latest string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			if e.Name() > latest {
				latest = e.Name()
			}
		}
	}
	if latest == "" {
		return "", fmt.Errorf("no raw data found in %s", dir)
	}
	return latest, nil
}

// ─── Source-specific raw data types ──────────────────────────

// SlackRawData is the on-disk format for cached Slack data.
type SlackRawData struct {
	FetchedAt   string              `json:"fetched_at"`
	Channels    []SlackChannel      `json:"channels"`
	Users       []SlackUser         `json:"users"`
	ChannelMsgs []SlackChannelMsgs  `json:"channel_msgs"`
}

// SlackChannelMsgs holds messages for a single channel.
type SlackChannelMsgs struct {
	ChannelID   string         `json:"channel_id"`
	ChannelName string         `json:"channel_name"`
	Messages    []SlackMessage `json:"messages"`
}

// LinearRawData is the on-disk format for cached Linear data.
type LinearRawData struct {
	FetchedAt string          `json:"fetched_at"`
	Issues    json.RawMessage `json:"issues"`
	Projects  json.RawMessage `json:"projects"`
	Users     json.RawMessage `json:"users"`
}

// NotionRawData is the on-disk format for cached Notion data.
type NotionRawData struct {
	FetchedAt string          `json:"fetched_at"`
	Pages     json.RawMessage `json:"pages"`
}

// RSSRawData is the on-disk format for cached RSS data.
type RSSRawData struct {
	FetchedAt string          `json:"fetched_at"`
	Feeds     json.RawMessage `json:"feeds"`
}
