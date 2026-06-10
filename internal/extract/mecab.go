package extract

import (
	"strings"
	"unicode"
)

// MecabExtractor extracts entities using MeCab-style heuristic for Korean text.
// Since CGO MeCab binding is complex, this uses a heuristic approach:
// - Korean noun detection via morphological patterns
// - English capitalized word detection
// - Number-based entity detection (versions, dates)
type MecabExtractor struct {
	minLen int
}

func NewMecabExtractor() *MecabExtractor {
	return &MecabExtractor{minLen: 2}
}

func (e *MecabExtractor) Name() string { return "mecab" }

func (e *MecabExtractor) Extract(text string) (*ExtractResult, error) {
	var entities []Entity

	// 1) Korean entity extraction: extract consecutive Korean syllable runs (2+ chars)
	// This is a simplified heuristic — proper MeCab would do morphological analysis
	koreanRuns := extractKoreanRuns(text)
	for _, run := range koreanRuns {
		if len([]rune(run)) >= e.minLen {
			entities = append(entities, Entity{
				Name:   run,
				Type:   "person_or_concept", // MeCab can't distinguish, use generic
				Source: "mecab",
			})
		}
	}

	// 2) English capitalized words
	engEntities := extractCapitalized(text)
	entities = append(entities, engEntities...)

	// 3) Version/date patterns
	versionEntities := extractPatterns(text)
	entities = append(entities, versionEntities...)

	return &ExtractResult{
		Entities: entities,
		Method:   "mecab",
		Count:    len(entities),
	}, nil
}

// extractKoreanRuns extracts runs of Korean characters (2+ runes).
func extractKoreanRuns(text string) []string {
	var results []string
	runes := []rune(text)
	start := -1

	for i, r := range runes {
		isKorean := (r >= 0xAC00 && r <= 0xD7A3) || (r >= 0x3130 && r <= 0x318F)
		if isKorean {
			if start == -1 {
				start = i
			}
		} else {
			if start != -1 && i-start >= 2 {
				results = append(results, string(runes[start:i]))
			}
			start = -1
		}
	}
	// Handle trailing
	if start != -1 && len(runes)-start >= 2 {
		results = append(results, string(runes[start:]))
	}

	return results
}

// extractCapitalized extracts English capitalized words (potential proper nouns).
func extractCapitalized(text string) []Entity {
	var entities []Entity
	fields := strings.Fields(text)
	for _, f := range fields {
		f = strings.Trim(f, ".,;:!?()[]{}\"'")
		if len(f) >= 2 {
			runes := []rune(f)
			if unicode.IsUpper(runes[0]) && len(runes) > 1 {
				// Check if it's mostly alphabetic
				alphaCount := 0
				for _, r := range runes {
					if unicode.IsLetter(r) {
						alphaCount++
					}
				}
				if alphaCount == len(runes) {
					entities = append(entities, Entity{
						Name:   f,
						Type:   "person_or_org",
						Source: "mecab",
					})
				}
			}
		}
	}
	return entities
}

// extractPatterns extracts version numbers and date-like patterns.
func extractPatterns(text string) []Entity {
	var entities []Entity
	fields := strings.Fields(text)
	for _, f := range fields {
		// Version patterns: v0.1.0, 0.1.0, etc.
		if strings.HasPrefix(f, "v") && len(f) > 1 {
			entities = append(entities, Entity{
				Name:   f,
				Type:   "version",
				Source: "mecab",
			})
		}
	}
	return entities
}
