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

// ExtractKeywords performs lightweight frequency-based keyword extraction,
// used when no analysis model is configured.
func ExtractKeywords(text string, topK int) []string {
	freq := map[string]int{}
	stopwords := map[string]bool{
		"the": true, "and": true, "for": true, "are": true, "but": true,
		"not": true, "you": true, "all": true, "can": true, "her": true,
		"was": true, "one": true, "our": true, "this": true, "has": true,
		"的": true, "了": true, "和": true, "是": true, "在": true,
		"我们": true, "他们": true, "一个": true, "进行": true,
	}
	for _, w := range strings.Fields(strings.ToLower(text)) {
		w = strings.Trim(w, "，。、,.!?;:()[]{}\"'` \t\n")
		if len(w) < 2 || len(w) > 32 || stopwords[w] {
			continue
		}
		freq[w]++
	}
	type kv struct {
		k string
		v int
	}
	pairs := make([]kv, 0, len(freq))
	for k, v := range freq {
		pairs = append(pairs, kv{k, v})
	}
	// simple selection sort to avoid importing sort ordering noise
	for i := 0; i < len(pairs); i++ {
		best := i
		for j := i + 1; j < len(pairs); j++ {
			if pairs[j].v > pairs[best].v {
				best = j
			}
		}
		pairs[i], pairs[best] = pairs[best], pairs[i]
	}
	out := []string{}
	for i := 0; i < len(pairs) && i < topK; i++ {
		out = append(out, pairs[i].k)
	}
	return out
}
