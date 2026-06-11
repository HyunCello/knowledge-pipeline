package reindex

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hyuncello/kg/internal/model"
)

// ObsidianIngester reads markdown files from an Obsidian vault and produces Chunks.
type ObsidianIngester struct {
	VaultPath string       // Root path of the Obsidian vault
	Chunker   *Chunker    // Text chunker
	mu        sync.Mutex   // Protects progress counters
	FilesRead int          // Number of files read
	TotalSize int64        // Total bytes read
}

// NewObsidianIngester creates a new ObsidianIngester.
func NewObsidianIngester(vaultPath string, maxChunkSize, overlap int) *ObsidianIngester {
	return &ObsidianIngester{
		VaultPath: vaultPath,
		Chunker:   NewChunker(maxChunkSize, overlap),
	}
}

// Name returns the source name for this ingester.
func (o *ObsidianIngester) Name() string {
	return "obsidian"
}

// Ingest walks the vault directory, reads .md files, and produces Chunks.
func (o *ObsidianIngester) Ingest(progress func(done, total int)) ([]model.Chunk, error) {
	var chunks []model.Chunk
	var mdFiles []string

	// Collect all .md files first (for progress counting)
	err := filepath.WalkDir(o.VaultPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Skip hidden directories (.obsidian, .omx, etc.)
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			mdFiles = append(mdFiles, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk vault %s: %w", o.VaultPath, err)
	}

	total := len(mdFiles)
	now := time.Now().Unix()

	for i, filePath := range mdFiles {
		// Compute relative path for doc_id
		relPath, err := filepath.Rel(o.VaultPath, filePath)
		if err != nil {
			relPath = filePath
		}

		data, err := os.ReadFile(filePath)
		if err != nil {
			fmt.Printf("  warning: cannot read %s: %v\n", filePath, err)
			continue
		}

		o.mu.Lock()
		o.FilesRead++
		o.TotalSize += int64(len(data))
		o.mu.Unlock()

		content := string(data)

		// Split into chunks
		textChunks := SplitMarkdown(o.Chunker, content)
		for ci, text := range textChunks {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}

			chunkID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("obsidian:%s:%d", relPath, ci))).String()
			chunk := model.Chunk{
				ChunkID:      chunkID,
				SourceNodeID: relPath,
				Source:       "obsidian",
				Content:      text,
				CreatedAt:    now,
				DocID:        relPath,
				ChunkIndex:   ci,
			}
			chunks = append(chunks, chunk)
		}

		if progress != nil {
			progress(i+1, total)
		}
	}

	return chunks, nil
}

// CountFiles returns the number of .md files in the vault (for progress display).
func (o *ObsidianIngester) CountFiles() (int, error) {
	count := 0
	err := filepath.WalkDir(o.VaultPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			count++
		}
		return nil
	})
	return count, err
}
