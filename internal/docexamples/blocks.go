// Package docexamples extracts fenced code examples from Markdown documents.
package docexamples

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Block is one fenced code example from a Markdown document.
type Block struct {
	File     string
	Line     int
	Language string
	Heading  string
	Content  string
}

// Extract reads the named Markdown files below root and returns their fenced
// code blocks in document order. Line is the opening fence line.
func Extract(root string, files ...string) ([]Block, error) {
	blocks := make([]Block, 0)
	for _, file := range files {
		contents, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", file, err)
		}
		extracted, err := extractFile(file, string(contents))
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, extracted...)
	}
	return blocks, nil
}

func extractFile(file, contents string) ([]Block, error) {
	lines := strings.Split(strings.ReplaceAll(contents, "\r\n", "\n"), "\n")
	blocks := make([]Block, 0)
	heading := ""
	language := ""
	start := 0
	inFence := false
	var content strings.Builder
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if strings.HasPrefix(trimmed, "#") {
				heading = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
				continue
			}
			if strings.HasPrefix(trimmed, "```") {
				inFence = true
				language = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				start = index + 1
				content.Reset()
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			blocks = append(blocks, Block{
				File:     file,
				Line:     start,
				Language: language,
				Heading:  heading,
				Content:  content.String(),
			})
			inFence = false
			continue
		}
		content.WriteString(line)
		content.WriteByte('\n')
	}
	if inFence {
		return nil, fmt.Errorf("%s:%d: unclosed code block", file, start)
	}
	return blocks, nil
}
