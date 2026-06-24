package query

import (
	"fmt"
	"log"
	"strings"

	"github.com/hyuncello/kg/internal/model"
	"github.com/pkoukk/tiktoken-go"
)

// TokenBudget manages token budgets for the query pipeline context.
// It splits the total MaxTokens into three buckets: entity descriptions,
// relation descriptions, and summaries/remaining context.
type TokenBudget struct {
	MaxTokens      int
	EntityBudget   int
	RelationBudget int
	SummaryBudget  int
	tokenizer      *tiktoken.Tiktoken
}

// NewTokenBudget creates a TokenBudget with default splits:
// 30% entity, 20% relation, 50% summary/remaining.
// If maxTokens <= 0, defaults to 32768 (generous for 1M context models).
// If maxTokens == -1, returns nil (budget disabled).
func NewTokenBudget(maxTokens int) *TokenBudget {
	if maxTokens == -1 {
		return nil
	}
	if maxTokens <= 0 {
		maxTokens = 32768
	}
	tb := &TokenBudget{
		MaxTokens:      maxTokens,
		EntityBudget:   maxTokens * 30 / 100,
		RelationBudget: maxTokens * 20 / 100,
		SummaryBudget:  maxTokens * 50 / 100,
	}
	// Try to initialize the tiktoken encoder; if it fails, CountTokens
	// will fall back to a rough len(text)/4 estimate.
	tke, err := tiktoken.GetEncoding("cl100k_base")
	if err != nil {
		log.Printf("[budget] tiktoken cl100k_base unavailable, using len/4 fallback: %v", err)
		tb.tokenizer = nil
	} else {
		tb.tokenizer = tke
	}
	return tb
}

// SetBudgets sets custom budget splits. Returns the receiver for chaining.
// The values are taken as-is (no normalization); callers are responsible for
// ensuring they sum to MaxTokens if that is desired.
func (tb *TokenBudget) SetBudgets(entity, relation, summary int) *TokenBudget {
	tb.EntityBudget = entity
	tb.RelationBudget = relation
	tb.SummaryBudget = summary
	return tb
}

// CountTokens counts tokens in text using tiktoken cl100k_base.
// If the tokenizer failed to initialize, falls back to len(text)/4.
func (tb *TokenBudget) CountTokens(text string) int {
	if tb.tokenizer == nil {
		return len(text) / 4
	}
	tokens := tb.tokenizer.Encode(text, nil, nil)
	return len(tokens)
}

// TrimResults trims search results to fit within the given token budget.
// Results are assumed to be sorted by relevance. Each result's Content
// field is counted. If a single result exceeds the remaining budget, its
// Content is truncated to fit (by tokens, falling back to a byte estimate
// when the tokenizer is unavailable).
func (tb *TokenBudget) TrimResults(results []model.SearchResult, budget int) []model.SearchResult {
	if budget <= 0 || len(results) == 0 {
		return nil
	}
	trimmed := make([]model.SearchResult, 0, len(results))
	remaining := budget
	for _, r := range results {
		if remaining <= 0 {
			break
		}
		tokens := tb.CountTokens(r.Content)
		if tokens <= remaining {
			trimmed = append(trimmed, r)
			remaining -= tokens
			continue
		}
		// Truncate content to fit remaining budget.
		truncated := truncateToTokens(tb, r.Content, remaining)
		r.Content = truncated
		trimmed = append(trimmed, r)
		remaining = 0
		break
	}
	return trimmed
}

// truncateToTokens truncates text to approximately maxTokens tokens.
// When a tokenizer is available it decodes a prefix of the encoded tokens;
// otherwise it falls back to a byte-length estimate (maxTokens*4).
func truncateToTokens(tb *TokenBudget, text string, maxTokens int) string {
	if maxTokens <= 0 {
		return ""
	}
	if tb.tokenizer == nil {
		// Fallback: ~4 bytes per token.
		maxBytes := maxTokens * 4
		if maxBytes >= len(text) {
			return text
		}
		return text[:maxBytes]
	}
	tokens := tb.tokenizer.Encode(text, nil, nil)
	if len(tokens) <= maxTokens {
		return text
	}
	// Decode returns a string with no error in tiktoken-go v0.1.8.
	return tb.tokenizer.Decode(tokens[:maxTokens])
}

// ApplyBudget applies the token budget to a QueryResult. If the total tokens
// across all search results are within MaxTokens, the result is returned
// unchanged. Otherwise, results are trimmed to fit SummaryBudget.
func (tb *TokenBudget) ApplyBudget(result *model.QueryResult) *model.QueryResult {
	if result == nil {
		return nil
	}
	totalTokens := 0
	for _, r := range result.SearchResults {
		totalTokens += tb.CountTokens(r.Content)
	}
	if totalTokens <= tb.MaxTokens {
		return result
	}
	originalCount := len(result.SearchResults)
	originalTokens := totalTokens
	trimmed := tb.TrimResults(result.SearchResults, tb.SummaryBudget)
	result.SearchResults = trimmed
	afterTokens := 0
	for _, r := range result.SearchResults {
		afterTokens += tb.CountTokens(r.Content)
	}
	log.Printf("[budget] trimmed results: %d -> %d, tokens %d -> %d (budget=%d)",
		originalCount, len(result.SearchResults), originalTokens, afterTokens, tb.SummaryBudget)
	return result
}

// BudgetInfo returns a human-readable string showing token usage for a
// QueryResult: total tokens, per-result breakdown, and remaining budget.
func (tb *TokenBudget) BudgetInfo(result *model.QueryResult) string {
	if result == nil {
		return "BudgetInfo: <nil result>"
	}
	var sb strings.Builder
	totalTokens := 0
	fmt.Fprintf(&sb, "Token Budget Info:\n")
	fmt.Fprintf(&sb, "  MaxTokens=%d (entity=%d, relation=%d, summary=%d)\n",
		tb.MaxTokens, tb.EntityBudget, tb.RelationBudget, tb.SummaryBudget)
	fmt.Fprintf(&sb, "  Results: %d\n", len(result.SearchResults))
	for i, r := range result.SearchResults {
		tokens := tb.CountTokens(r.Content)
		totalTokens += tokens
		fmt.Fprintf(&sb, "    [%d] docID=%s source=%s tokens=%d\n", i, r.DocID, r.Source, tokens)
	}
	remaining := tb.MaxTokens - totalTokens
	fmt.Fprintf(&sb, "  Total tokens: %d\n", totalTokens)
	fmt.Fprintf(&sb, "  Budget remaining: %d\n", remaining)
	return sb.String()
}
