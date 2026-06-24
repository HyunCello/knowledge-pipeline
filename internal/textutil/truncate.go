package textutil

import "unicode/utf8"

// Truncate truncates a string to maxLen, respecting UTF-8 rune boundaries.
func Truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	i := maxLen
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "..."
}
