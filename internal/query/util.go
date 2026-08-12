package query

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// extractKeywords splits a query string into search keywords.
// For Korean text, it also generates 2-character sliding window tokens
// to handle cases where words are concatenated without spaces (e.g., "로봇축구").
func extractKeywords(query string) []string {
	parts := strings.Fields(query)
	keywords := make([]string, 0, len(parts)+4)

	// Add space-split tokens
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len(p) >= 2 {
			keywords = append(keywords, p)
		} else if len(p) == 1 && unicode.IsDigit([]rune(p)[0]) {
			// Single-digit tokens (e.g., "5" in "ALICE 5") are meaningful
			// for version numbers — keep them.
			keywords = append(keywords, p)
		}
	}

	// For Korean text, generate 2-char sliding window tokens
	// This helps match "로봇" in "로봇축구"
	if hasKorean(query) {
		runes := []rune(query)
		if len(runes) >= 4 {
			// Generate 2-rune sliding windows (skip spaces)
			filtered := make([]rune, 0, len(runes))
			for _, r := range runes {
				if !unicode.IsSpace(r) {
					filtered = append(filtered, r)
				}
			}
			// Add bigrams (2-rune pairs)
			for i := 0; i+1 < len(filtered); i += 2 {
				bigram := string(filtered[i:i+2])
				if len(bigram) >= 4 { // at least 2 Korean chars = 6 bytes
					keywords = append(keywords, bigram)
				}
			}
			// Also add 3-rune windows for better match
			for i := 0; i+2 < len(filtered); i += 3 {
				token := string(filtered[i:i+3])
				if len(token) >= 4 {
					keywords = append(keywords, token)
				}
			}
		}
	}

	// Deduplicate
	seen := make(map[string]bool)
	deduped := make([]string, 0, len(keywords))
	for _, k := range keywords {
		if !seen[k] {
			seen[k] = true
			deduped = append(deduped, k)
		}
	}

	// If still empty, use the whole query
	if len(deduped) == 0 && len(strings.TrimSpace(query)) >= 2 {
		deduped = append(deduped, strings.TrimSpace(query))
	}

	return deduped
}

// hasKorean returns true if the string contains Korean characters.
func hasKorean(s string) bool {
	for _, r := range s {
		if (r >= 0xAC00 && r <= 0xD7A3) || // Hangul Syllables
			(r >= 0x1100 && r <= 0x11FF) || // Hangul Jamo
			(r >= 0x3130 && r <= 0x318F) { // Hangul Compatibility Jamo
			return true
		}
	}
	return false
}

// runeLen returns the number of runes in a string.
func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}
