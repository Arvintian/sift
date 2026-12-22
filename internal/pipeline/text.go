package pipeline

import (
	"encoding/json"
	"strings"
)

// ExtractText converts raw file bytes into plain text. Supports plain text,
// Markdown and JSON natively; other binaries yield a best-effort string.
func ExtractText(filename string, data []byte) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".json"):
		var v any
		if err := json.Unmarshal(data, &v); err == nil {
			return prettyJSON(v)
		}
		return string(data)
	case strings.HasSuffix(lower, ".csv"):
		return string(data)
	case strings.HasSuffix(lower, ".txt"), strings.HasSuffix(lower, ".md"),
		strings.HasSuffix(lower, ".markdown"), strings.HasSuffix(lower, ".log"):
		return stripBOM(data)
	default:
		// binary formats (pdf/docx) would plug in dedicated parsers here
		if looksTextual(data) {
			return stripBOM(data)
		}
		return ""
	}
}

func stripBOM(data []byte) string {
	return strings.TrimPrefix(string(data), "\ufeff")
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

// looksTextual reports whether the content is mostly printable text.
func looksTextual(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	printable := 0
	for _, b := range sample {
		if b == '\n' || b == '\r' || b == '\t' || (b >= 0x20 && b < 0x7f) || b >= 0x80 {
			printable++
		}
	}
	return float64(printable)/float64(len(sample)) > 0.85
}
