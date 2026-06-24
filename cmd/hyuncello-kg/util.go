package main

import (
	"os"
	"strings"
	"unicode/utf8"
)

func goVersion() string {
	return "1.26.4"
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	// Walk backwards from maxLen to find a valid rune boundary
	i := maxLen
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "..."
}

// readEnvKeyValue reads a specific key from ~/.hermes/.env
func readEnvKeyValue(key string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(home + "/.hermes/.env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		if k == key {
			return v
		}
	}
	return ""
}

// readEnvFile tries to read LINEAR_API_KEY from ~/.hermes/.env
// Deprecated: use readEnvKeyValue instead
func readEnvFile(existing string) string {
	if existing != "" {
		return existing
	}
	return readEnvKeyValue("LINEAR_API_KEY")
}
