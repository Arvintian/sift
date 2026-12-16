package pipeline

import (
	"strings"
	"testing"
)

func TestChunkerShortText(t *testing.T) {
	c := NewChunker(512, 50)
	chunks := c.Chunk("# Intro\nhello world\n\n# Body\nsecond section")
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2: %+v", len(chunks), chunks)
	}
	if chunks[0].SectionTitle != "Intro" || chunks[1].SectionTitle != "Body" {
		t.Errorf("section titles: %q %q", chunks[0].SectionTitle, chunks[1].SectionTitle)
	}
	if !strings.Contains(chunks[0].Content, "hello world") {
		t.Errorf("content: %q", chunks[0].Content)
	}
}

func TestChunkerEmptyText(t *testing.T) {
	if chunks := NewChunker(100, 10).Chunk("   \n\n  "); chunks != nil {
		t.Errorf("empty text should produce no chunks, got %d", len(chunks))
	}
}

func TestChunkerSplitsLongText(t *testing.T) {
	// 100 latin words, chunk size 30, overlap 10 -> step 20 -> ceil windows
	text := strings.Repeat("word ", 100)
	c := NewChunker(30, 10)
	chunks := c.Chunk(text)
	if len(chunks) < 4 {
		t.Fatalf("chunks = %d, want >= 4", len(chunks))
	}
	// every chunk stays within the size budget (± tokenization slack)
	for i, ch := range chunks {
		if n := EstimateTokens(ch.Content); n > 35 {
			t.Errorf("chunk %d has %d tokens", i, n)
		}
	}
}

func TestChunkerCJK(t *testing.T) {
	text := strings.Repeat("中文测试", 50) // 200 CJK runes
	c := NewChunker(60, 10)
	chunks := c.Chunk(text)
	if len(chunks) < 3 {
		t.Fatalf("chunks = %d, want >= 3", len(chunks))
	}
}

func TestNewChunkerDefaults(t *testing.T) {
	c := NewChunker(0, -5)
	if c.ChunkSize != 512 {
		t.Errorf("ChunkSize = %d, want 512", c.ChunkSize)
	}
	if c.ChunkOverlap != 51 {
		t.Errorf("ChunkOverlap = %d, want 51", c.ChunkOverlap)
	}
	c = NewChunker(100, 100)
	if c.ChunkOverlap != 10 {
		t.Errorf("overlap >= size should fall back to size/10, got %d", c.ChunkOverlap)
	}
}

func TestExtractText(t *testing.T) {
	if got := ExtractText("a.txt", []byte("plain text")); got != "plain text" {
		t.Errorf("txt: %q", got)
	}
	if got := ExtractText("a.md", []byte("\ufeffbom")); got != "bom" {
		t.Errorf("BOM strip: %q", got)
	}
	if got := ExtractText("a.json", []byte(`{"k":1}`)); !strings.Contains(got, `"k": 1`) {
		t.Errorf("json pretty: %q", got)
	}
	// broken json falls back to raw bytes
	if got := ExtractText("a.json", []byte("{broken")); got != "{broken" {
		t.Errorf("json fallback: %q", got)
	}
	// binary junk yields nothing
	if got := ExtractText("a.pdf", []byte{0x00, 0x01, 0xFF, 0xFE, 0x00}); got != "" {
		t.Errorf("binary: %q", got)
	}
	// unknown extension with textual content passes through
	if got := ExtractText("weird.bin", []byte("mostly printable")); !strings.Contains(got, "printable") {
		t.Errorf("textual passthrough: %q", got)
	}
}

func TestEstimateTokens(t *testing.T) {
	if n := EstimateTokens("hello world"); n != 2 {
		t.Errorf("latin words: %d", n)
	}
	if n := EstimateTokens("中文测试"); n != 4 {
		t.Errorf("CJK runes: %d", n)
	}
}

func TestExtractKeywords(t *testing.T) {
	text := "golang go go golang rust python python python"
	kw := ExtractKeywords(text, 2)
	if len(kw) == 0 || kw[0] != "python" {
		t.Errorf("keywords = %v", kw)
	}
}
