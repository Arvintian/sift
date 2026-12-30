// Package pipeline implements the asynchronous document ingest pipeline:
// fetch file -> extract text -> chunk -> embed -> index vectors.
package pipeline

import (
	"strings"
	"sync"
	"unicode"

	"github.com/tiktoken-go/tokenizer"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	gttext "github.com/yuin/goldmark/text"
)

// Chunk is a produced text segment.
type Chunk struct {
	SectionTitle string
	Content      string
}

// Chunker splits Markdown into segments sized in cl100k_base tokens. It
// parses the document with goldmark so that blocks (headings, paragraphs,
// code fences, lists) are split at real structural boundaries instead of
// raw lines.
type Chunker struct {
	ChunkSize    int
	ChunkOverlap int
	md           goldmark.Markdown
}

// NewChunker validates and builds a chunker with sane defaults.
func NewChunker(size, overlap int) *Chunker {
	if size <= 0 {
		size = 1024
	}
	if overlap < 0 || overlap >= size {
		overlap = 128
		if overlap >= size {
			overlap = size / 10
		}
	}
	return &Chunker{ChunkSize: size, ChunkOverlap: overlap, md: goldmark.New()}
}

// Chunk parses the Markdown and splits it into chunks, tracking the most
// recent heading as the section title.
func (c *Chunker) Chunk(input string) []Chunk {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil
	}

	source := []byte(input)
	doc := c.md.Parser().Parse(gttext.NewReader(source))
	if doc.ChildCount() == 0 {
		return nil
	}

	var chunks []Chunk
	heading := ""
	for child := doc.FirstChild(); child != nil; child = child.NextSibling() {
		if h, ok := child.(*ast.Heading); ok {
			// Headings label subsequent content but are not indexed
			// as chunk content themselves.
			heading = strings.TrimSpace(string(h.Text(source)))
			continue
		}
		raw := nodeSource(child, source)
		if raw == "" {
			continue
		}
		for _, seg := range c.splitLong(raw) {
			chunks = append(chunks, Chunk{SectionTitle: heading, Content: seg})
		}
	}
	return chunks
}

// nodeSource returns the raw Markdown source of a block-level node, taken
// as the byte span covered by the node and its descendants. Slicing the
// source (rather than concatenating children) preserves indentation and
// formatting of nested structures such as nested lists and block quotes.
func nodeSource(n ast.Node, source []byte) string {
	start, end, ok := nodeRange(n, source)
	if !ok {
		return ""
	}
	return strings.TrimSpace(string(source[start:end]))
}

// nodeRange returns the byte span of a node in the source. Container nodes
// (lists, block quotes) carry no line spans of their own; their span is the
// union of their descendants', extended backwards over the container's own
// marker syntax (list bullets, quote bars) which no child line covers.
func nodeRange(n ast.Node, source []byte) (start, end int, ok bool) {
	if lines := n.Lines(); lines.Len() > 0 {
		return lines.At(0).Start, lines.At(lines.Len() - 1).Stop, true
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		cs, ce, cok := nodeRange(child, source)
		if !cok {
			continue
		}
		if !ok {
			start, end, ok = cs, ce, true
			continue
		}
		if cs < start {
			start = cs
		}
		if ce > end {
			end = ce
		}
	}
	if ok {
		start = extendOverMarker(n, source, start)
	}
	return start, end, ok
}

// extendOverMarker walks start backwards over the marker syntax of the
// node's first line: list bullets ("- ", "1. ") and block quote bars
// ("> "), plus the indentation in front of them.
func extendOverMarker(n ast.Node, source []byte, start int) int {
	var allowed func(byte) bool
	switch n.(type) {
	case *ast.ListItem:
		allowed = func(b byte) bool {
			return b == ' ' || b == '\t' || b == '-' || b == '+' || b == '*' ||
				b == '.' || (b >= '0' && b <= '9')
		}
	case *ast.Blockquote:
		allowed = func(b byte) bool { return b == ' ' || b == '\t' || b == '>' }
	default:
		return start
	}
	for start > 0 && allowed(source[start-1]) {
		start--
	}
	return start
}

// tiktokenCodec lazily loads the cl100k_base codec (vocabularies are
// embedded in the library, no runtime download). It is nil only if loading
// fails, in which case chunking falls back to the heuristic estimator.
var tiktokenCodec = sync.OnceValue(func() tokenizer.Codec {
	codec, err := tokenizer.Get(tokenizer.Cl100kBase)
	if err != nil {
		return nil
	}
	return codec
})

// splitLong slices one block into size/overlap token windows. With the
// tiktoken codec available, windows are cut at real token boundaries;
// otherwise it falls back to word/CJK-rune windows.
func (c *Chunker) splitLong(text string) []string {
	if codec := tiktokenCodec(); codec != nil {
		if segs, ok := splitByTokens(codec, text, c.ChunkSize, c.ChunkOverlap); ok {
			return segs
		}
	}
	tokens := EstimateTokens(text)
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

// splitByTokens cuts text into windows of real BPE tokens with overlap.
// It reports false when encoding fails so the caller can fall back to the
// heuristic path; a single undecodable window degrades to the joined token
// strings instead of discarding the whole block.
func splitByTokens(codec tokenizer.Codec, text string, size, overlap int) ([]string, bool) {
	ids, tokens, err := codec.Encode(text)
	if err != nil {
		return nil, false
	}
	if len(ids) <= size {
		return []string{strings.TrimSpace(text)}, true
	}

	step := size - overlap
	var out []string
	for i := 0; i < len(ids); i += step {
		end := i + size
		if end > len(ids) {
			end = len(ids)
		}
		seg, err := codec.Decode(ids[i:end])
		if err != nil {
			// Token strings are contiguous slices of the input, so
			// joining them reproduces the window's original text.
			seg = strings.Join(tokens[i:end], "")
		}
		seg = strings.TrimSpace(seg)
		if seg != "" {
			out = append(out, seg)
		}
		if end >= len(ids) {
			break
		}
	}
	return out, len(out) > 0
}

// heuristicTokens approximates token count: latin words + CJK runes.
// Used only as a fallback when the tiktoken codec is unavailable.
func heuristicTokens(s string) int {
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

// EstimateTokens returns the token count of a string using the cl100k_base
// encoding (falling back to a latin-word/CJK-rune heuristic if the codec
// cannot be loaded).
func EstimateTokens(s string) int {
	if codec := tiktokenCodec(); codec != nil {
		if n, err := codec.Count(s); err == nil {
			return n
		}
	}
	return heuristicTokens(s)
}
