package reindex

import (
	"regexp"
	"strings"
)

// SplitMarkdown splits markdown content into chunks using heading boundaries.
// It first splits by headings (##, ###, etc.), then applies the Chunker
// for any sections that exceed maxSize.
func SplitMarkdown(chunker *Chunker, content string) []string {
	// Extract frontmatter (YAML between --- markers at the start)
	content = stripFrontmatter(content)

	// If content is small enough, return as single chunk
	if len(content) <= chunker.MaxSize {
		content = strings.TrimSpace(content)
		if content == "" {
			return nil
		}
		return []string{content}
	}

	// Split by headings
	sections := splitByHeadings(content)

	// Now chunk each section that's too long
	var chunks []string
	for _, section := range sections {
		section = strings.TrimSpace(section)
		if section == "" {
			continue
		}
		sectionChunks := chunker.Split(section)
		chunks = append(chunks, sectionChunks...)
	}

	return chunks
}

// headingRe matches markdown headings: # ## ### etc.
var headingRe = regexp.MustCompile(`(?m)^(#{1,6}\s+.+)$`)

// splitByHeadings splits content at heading boundaries, keeping the heading
// with the content that follows it.
func splitByHeadings(content string) []string {
	matches := headingRe.FindAllStringIndex(content, -1)

	if len(matches) == 0 {
		return []string{content}
	}

	var sections []string

	// Content before first heading
	if matches[0][0] > 0 {
		pre := strings.TrimSpace(content[:matches[0][0]])
		if pre != "" {
			sections = append(sections, pre)
		}
	}

	for i, m := range matches {
		start := m[0]
		end := len(content)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		section := strings.TrimSpace(content[start:end])
		if section != "" {
			sections = append(sections, section)
		}
	}

	return sections
}

// frontmatterRe matches YAML frontmatter (--- ... ---)
var frontmatterRe = regexp.MustCompile(`(?s)^---\s*\n(.*?)\n---\s*\n?`)

func stripFrontmatter(content string) string {
	return frontmatterRe.ReplaceAllString(content, "")
}
