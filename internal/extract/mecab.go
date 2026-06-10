package extract

import (
	"bytes"
	"os/exec"
	"strings"
	"unicode"
)

// MecabExtractor extracts entities using the MeCab morphological analyzer.
// It calls the `mecab` binary as a subprocess and parses the output to find
// nouns (NNG) and proper nouns (NNP). If MeCab is not available, it falls
// back to a heuristic-based extraction.
type MecabExtractor struct {
	minLen   int
	mecabPath string // path to mecab binary; empty = auto-detect via PATH
}

// NewMecabExtractor creates a MecabExtractor that uses the mecab binary
// found in the system PATH.
func NewMecabExtractor() *MecabExtractor {
	return &MecabExtractor{minLen: 2}
}

// NewMecabExtractorWithPath creates a MecabExtractor with an explicit mecab binary path.
// If the path does not exist, Extract will fall back to heuristics.
func NewMecabExtractorWithPath(mecabPath string) *MecabExtractor {
	return &MecabExtractor{minLen: 2, mecabPath: mecabPath}
}

func (e *MecabExtractor) Name() string { return "mecab" }

// Extract runs MeCab on the input text and collects nouns/proper nouns.
// Falls back to heuristic extraction if MeCab is unavailable.
func (e *MecabExtractor) Extract(text string) (*ExtractResult, error) {
	if text == "" {
		return &ExtractResult{Method: "mecab"}, nil
	}

	entities := e.extractWithMeCab(text)
	if entities == nil {
		// MeCab not available — use heuristic fallback
		entities = e.extractHeuristic(text)
	}

	return &ExtractResult{
		Entities: entities,
		Method:   "mecab",
		Count:    len(entities),
	}, nil
}

// extractWithMeCab invokes the mecab subprocess and parses the output.
// Returns nil if MeCab is not available or fails.
func (e *MecabExtractor) extractWithMeCab(text string) []Entity {
	mecabBin := e.mecabPath
	if mecabBin == "" {
		mecabBin = "mecab"
	}

	// Check if mecab is reachable
	if e.mecabPath == "" {
		if _, err := exec.LookPath("mecab"); err != nil {
			return nil
		}
	}

	cmd := exec.Command(mecabBin)
	cmd.Stdin = strings.NewReader(text)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil
	}

	return e.parseMeCabOutput(stdout.String())
}

// parseMeCabOutput parses MeCab's default ChaSen-style output.
// Each line: surface\tpos,subtype,...  or "EOS"
// Korean (mecab-ko-dic) tags: NNG=일반명사, NNP=고유명사
// Japanese (mecab-ipadic) tags: 명사 general/subtype patterns
func (e *MecabExtractor) parseMeCabOutput(output string) []Entity {
	var entities []Entity
	seen := make(map[string]bool)

	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" || line == "EOS" {
			continue
		}

		// Format: surface\tfeature
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		surface := parts[0]
		feature := parts[1]

		if !isNounTag(feature) {
			continue
		}

		// Filter: minimum length in runes
		if len([]rune(surface)) < e.minLen {
			continue
		}

		// Deduplicate
		if seen[surface] {
			continue
		}
		seen[surface] = true

		entityType := nounType(feature)
		entities = append(entities, Entity{
			Name:       surface,
			Type:       entityType,
			Source:     "mecab",
			Confidence: 0, // PipelineExtractor will assign via mecabConfidence()
			Tier:       3,
		})
	}

	return entities
}

// isNounTag checks if the MeCab feature string indicates a noun.
// Supports both Korean (mecab-ko-dic) and Japanese (ipadic) tag formats.
func isNounTag(feature string) bool {
	fields := strings.Split(feature, ",")
	if len(fields) == 0 {
		return false
	}
	pos := fields[0]
	subtype := ""
	if len(fields) > 1 {
		subtype = fields[1]
	}

	// Korean mecab-ko-dic: NNG (일반명사), NNP (고유명사)
	if pos == "NNG" || pos == "NNP" {
		return true
	}

	// Japanese mecab-ipadic: 명사
	if pos == "명사" {
		return true
	}

	// Some dictionaries use "Noun" or "명사" with subtypes
	if pos == "Noun" {
		return true
	}

	// Korean mecab-ko-dic can also have compound tags
	// e.g., "NNG,*,T,로봇,*,*,*,*"
	_ = subtype
	return false
}

// nounType maps the MeCab feature to an entity type string.
func nounType(feature string) string {
	fields := strings.Split(feature, ",")
	if len(fields) == 0 {
		return "noun"
	}
	pos := fields[0]

	switch pos {
	case "NNP":
		// Proper noun — check mecab-ko-dic subtype for finer classification
		if len(fields) > 1 {
			switch fields[1] {
			case "인명":
				return "person"
			case "지명":
				return "location"
			case "조직":
				return "organization"
			}
		}
		return "proper_noun"
	case "NNG":
		return "common_noun"
	default:
		return "noun"
	}
}

// extractHeuristic is the fallback when MeCab is not available.
// It uses simple pattern-based extraction.
func (e *MecabExtractor) extractHeuristic(text string) []Entity {
	var entities []Entity
	seen := make(map[string]bool)

	// 1) Korean runs
	koreanRuns := extractKoreanRuns(text)
	for _, run := range koreanRuns {
		if len([]rune(run)) >= e.minLen && !seen[run] {
			seen[run] = true
			entities = append(entities, Entity{
				Name:       run,
				Type:       "person_or_concept",
				Source:     "heuristic",
				Confidence: 0.15,
				Tier:       4,
			})
		}
	}

	// 2) English capitalized words
	engEntities := extractCapitalized(text)
	for _, ent := range engEntities {
		if !seen[ent.Name] {
			seen[ent.Name] = true
			entities = append(entities, ent)
		}
	}

	// 3) Version/date patterns
	versionEntities := extractPatterns(text)
	for _, ent := range versionEntities {
		if !seen[ent.Name] {
			seen[ent.Name] = true
			entities = append(entities, ent)
		}
	}

	return entities
}

// --- Keep the existing helper functions for heuristic fallback ---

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
		f = strings.Trim(f, ".,;:!?()[]{}\\\"'")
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
						Name:       f,
						Type:       "person_or_org",
						Source:     "heuristic",
						Confidence: 0.15,
						Tier:       4,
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
				Name:       f,
				Type:       "version",
				Source:     "heuristic",
				Confidence: 0.15,
				Tier:       4,
			})
		}
	}
	return entities
}
