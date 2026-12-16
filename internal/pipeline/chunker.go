// Package pipeline implements the asynchronous document ingest pipeline:
// fetch file -> extract text -> chunk -> embed -> index vectors.
package pipeline

import (
	"strings"
	"unicode"
)

// Chunk is a produced text segment.
type Chunk struct {
	SectionTitle string
	Content      string
}

// Chunker splits text into overlapping segments sized in approximate tokens
// (one CJK rune or one latin word ≈ 1 token).
type Chunker struct {
	ChunkSize    int
	ChunkOverlap int
}

// NewChunker validates and builds a chunker with sane defaults.
func NewChunker(size, overlap int) *Chunker {
	if size <= 0 {
		size = 512
	}
	if overlap < 0 || overlap >= size {
		overlap = size / 10
	}
	return &Chunker{ChunkSize: size, ChunkOverlap: overlap}
}

// Chunk splits text into chunks, tracking the most recent markdown heading
// as the section title.
func (c *Chunker) Chunk(text string) []Chunk {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	// Split into blocks: markdown headings start a new block, blank lines
	// separate paragraphs.
	type block struct {
		heading string
		text    string
	}
	var blocks []block
	heading := ""
	var cur strings.Builder
	flush := func() {
		t := strings.TrimSpace(cur.String())
		if t != "" {
			blocks = append(blocks, block{heading, t})
		}
		cur.Reset()
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			flush()
			heading = strings.TrimLeft(trimmed, "#")
			heading = strings.TrimSpace(heading)
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		cur.WriteString(line)
		cur.WriteString("\n")
	}
	flush()

	var chunks []Chunk
	for _, b := range blocks {
		for _, seg := range c.splitLong(b.text) {
			chunks = append(chunks, Chunk{SectionTitle: b.heading, Content: seg})
		}
	}
	return chunks
}

// splitLong slices one block into size/overlap token windows.
func (c *Chunker) splitLong(text string) []string {
	tokens := countTokens(text)
	if tokens <= c.ChunkSize {
		return []string{strings.TrimSpace(text)}
	}

	// Tokenize into words/CJK runes so slices rejoin cleanly.
	var parts []string
	var cur strings.Builder
	inWord := false
	for _, r := range text {
		isWord := !unicode.IsSpace(r) && (r < 0x80 || !unicode.Is(unicode.Han, r))
		if unicode.IsSpace(r) {
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			inWord = false
			continue
		}
		if isWord {
			if !inWord && cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			inWord = true
			cur.WriteRune(r)
			continue
		}
		// CJK rune: emit individually with the following punctuation attached
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		parts = append(parts, string(r))
		inWord = false
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}

	var out []string
	step := c.ChunkSize - c.ChunkOverlap
	for i := 0; i < len(parts); i += step {
		end := i + c.ChunkSize
		if end > len(parts) {
			end = len(parts)
		}
		seg := strings.TrimSpace(strings.Join(parts[i:end], ""))
		if seg != "" {
			out = append(out, seg)
		}
		if end >= len(parts) {
			break
		}
	}
	return out
}

// countTokens approximates token count: latin words + CJK runes.
func countTokens(s string) int {
	n, inWord := 0, false
	for _, r := range s {
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if r < 0x80 {
			if !inWord {
				n++
				inWord = true
			}
		} else {
			n++
		}
	}
	return n
}

// EstimateTokens approximates the token count of a string.
func EstimateTokens(s string) int { return countTokens(s) }
