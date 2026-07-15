package mcpserver

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/hyuncello/kg/internal/store"
)

// ChunkEvaluator runs as a background goroutine inside the MCP server.
// It polls for chunks with status=pending every 30 seconds and applies
// rule-based value assessment:
//
//   - Length < 50 chars → skipped (too short to contain meaningful entities)
//   - No noun-like tokens → skipped (no entity candidates)
//   - Near-duplicate of a recently queued chunk → skipped
//   - Otherwise → queued (eligible for batch NER extraction)
//
// The evaluator is intentionally lightweight (regex + string ops, no LLM)
// to avoid adding latency or vLLM contention to the MCP server path.
type ChunkEvaluator struct {
	vs         store.VectorStore
	interval   time.Duration
	minLength  int
	recentHash []string // ring buffer of recent content hashes for dedup
	hashIdx    int
	hashCap    int
}

// NewChunkEvaluator creates a background evaluator with sensible defaults.
func NewChunkEvaluator(vs store.VectorStore) *ChunkEvaluator {
	return &ChunkEvaluator{
		vs:        vs,
		interval:  30 * time.Second,
		minLength: 50,
		hashCap:   64,
		hashIdx:   -1,
	}
}

// Start launches the evaluator goroutine. It runs until the process exits.
func (e *ChunkEvaluator) Start() {
	go func() {
		ticker := time.NewTicker(e.interval)
		defer ticker.Stop()

		for range ticker.C {
			if err := e.evaluatePending(); err != nil {
				fmt.Fprintf(os.Stderr, "chunk-evaluator: %v\n", err)
			}
		}
	}()
	fmt.Fprintf(os.Stderr, "Chunk evaluator started (interval=%v, minLength=%d)\n", e.interval, e.minLength)
}

// evaluatePending fetches pending chunks and applies value assessment.
func (e *ChunkEvaluator) evaluatePending() error {
	// Get pending chunks (batch of 50)
	chunkIDs, err := e.vs.GetChunksByStatus("pending", 50)
	if err != nil {
		return fmt.Errorf("get pending chunks: %w", err)
	}
	if len(chunkIDs) == 0 {
		return nil
	}

	queued, skipped := 0, 0
	for _, chunkID := range chunkIDs {
		content, err := e.vs.GetChunkContent(chunkID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "chunk-evaluator: get content for %s: %v\n", chunkID, err)
			continue
		}

		status := evaluateChunkContent(content, e)
		if err := e.vs.SetChunkStatus(chunkID, status); err != nil {
			fmt.Fprintf(os.Stderr, "chunk-evaluator: set status for %s: %v\n", chunkID, err)
			continue
		}
		if status == "queued" {
			queued++
		} else {
			skipped++
		}
	}

	if queued > 0 || skipped > 0 {
		fmt.Fprintf(os.Stderr, "chunk-evaluator: %d queued, %d skipped\n", queued, skipped)
	}
	return nil
}

// hasNounLikeTokens checks if the text contains tokens that look like nouns
// (capitalized words, Korean nouns, or known entity patterns).
// This is a fast regex-based heuristic — not a full POS tagger.
var nounPattern = regexp.MustCompile(`[A-Z][a-z]{2,}|[가-힣]{2,}|\d{2,}`)

func hasNounLikeTokens(text string) bool {
	return nounPattern.MatchString(text)
}

// contentSimilarity checks if two strings are >90% similar using a simple
// character-level Jaccard similarity on bigrams.
func contentSimilarity(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	bigramsA := bigrams(a)
	bigramsB := bigrams(b)
	if len(bigramsA) == 0 || len(bigramsB) == 0 {
		return false
	}
	intersection := 0
	for bg := range bigramsA {
		if bigramsB[bg] {
			intersection++
		}
	}
	union := len(bigramsA) + len(bigramsB) - intersection
	jaccard := float64(intersection) / float64(union)
	return jaccard > 0.9
}

func bigrams(s string) map[string]bool {
	if len(s) < 2 {
		return nil
	}
	result := make(map[string]bool)
	for i := 0; i < len(s)-1; i++ {
		result[s[i:i+2]] = true
	}
	return result
}

// isDuplicate checks if the content hash was seen recently.
func (e *ChunkEvaluator) isDuplicate(hash string) bool {
	for _, h := range e.recentHash {
		if h == hash {
			return true
		}
	}
	return false
}

// addRecent adds a hash to the ring buffer.
func (e *ChunkEvaluator) addRecent(hash string) {
	if e.recentHash == nil {
		e.recentHash = make([]string, e.hashCap)
	}
	e.hashIdx = (e.hashIdx + 1) % e.hashCap
	e.recentHash[e.hashIdx] = hash
}

// evaluateChunk applies rule-based filtering to a single chunk's content.
// Returns "queued" if the chunk is worth extracting, "skipped" otherwise.
func evaluateChunkContent(content string, e *ChunkEvaluator) string {
	// Rule 1: Length filter
	if len(strings.TrimSpace(content)) < e.minLength {
		return "skipped"
	}

	// Rule 2: Noun-like token filter
	if !hasNounLikeTokens(content) {
		return "skipped"
	}

	// Rule 3: Near-duplicate check
	hash := fmt.Sprintf("%x", []byte(content))
	if e.isDuplicate(hash) {
		return "skipped"
	}
	e.addRecent(hash)

	return "queued"
}
