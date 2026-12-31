package service

import (
	"strings"
	"testing"

	"github.com/Arvintian/sift/internal/model"
)

func TestSanitizeRewrite(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain passthrough", "sift supported vector databases", "sift supported vector databases"},
		{"surrounding quotes", `"MySQL support in sift"`, "MySQL support in sift"},
		{"smart quotes", "“向量库选型”", "向量库选型"},
		{"label prefix", "Rewritten query: does sift support MySQL", "does sift support MySQL"},
		{"chinese label", "查询: sift 支持哪些数据库", "sift 支持哪些数据库"},
		{"multiline keeps first line", "does sift support MySQL\n\nExplanation: because the docs say so", "does sift support MySQL"},
		{"empty stays empty", "   \n ", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sanitizeRewrite(c.in); got != c.want {
				t.Errorf("sanitizeRewrite(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestSanitizeRewriteCapsLength(t *testing.T) {
	long := strings.Repeat("查", maxRewriteQueryRunes+100)
	got := sanitizeRewrite(long)
	if len([]rune(got)) != maxRewriteQueryRunes {
		t.Errorf("length = %d runes, want %d", len([]rune(got)), maxRewriteQueryRunes)
	}
}

func TestRewriteExtra(t *testing.T) {
	yes, no := true, false
	dim := 4096

	// nil model: thinking state unknown → thinking-sized cap, no override
	extra := rewriteExtra(nil)
	if _, ok := extra["enable_thinking"]; ok {
		t.Errorf("nil model must not send enable_thinking: %v", extra)
	}
	if extra["max_tokens"] != maxRewriteThinkingTokens {
		t.Errorf("nil model must get the thinking-sized cap: %v", extra)
	}

	// model with max_tokens configured: no per-call cap
	m := &model.AIModel{Config: model.AIModelConfig{MaxTokens: &dim}}
	if extra := rewriteExtra(m); len(extra) != 0 {
		t.Errorf("model max_tokens must win over the default cap: %v", extra)
	}

	// rewrite_thinking=false: sent, and the small cap applies
	m = &model.AIModel{Config: model.AIModelConfig{RewriteThinking: &no}}
	extra = rewriteExtra(m)
	if extra["enable_thinking"] != false {
		t.Errorf("rewrite_thinking=false must be sent: %v", extra)
	}
	if extra["max_tokens"] != maxRewriteTokens {
		t.Errorf("thinking off must use the small cap: %v", extra)
	}

	// rewrite_thinking=true: sent, thinking-sized cap
	m = &model.AIModel{Config: model.AIModelConfig{RewriteThinking: &yes}}
	extra = rewriteExtra(m)
	if extra["enable_thinking"] != true || extra["max_tokens"] != maxRewriteThinkingTokens {
		t.Errorf("rewrite_thinking=true must get the thinking-sized cap: %v", extra)
	}

	// model-level enable_thinking must NOT be sent, but informs the cap:
	// thinking on → thinking-sized cap, off → small cap
	m = &model.AIModel{Config: model.AIModelConfig{EnableThinking: &yes}}
	if extra := rewriteExtra(m); len(extra) != 1 || extra["max_tokens"] != maxRewriteThinkingTokens {
		t.Errorf("enable_thinking=true must not leak and must size the cap: %v", extra)
	}
	m = &model.AIModel{Config: model.AIModelConfig{EnableThinking: &no}}
	if extra := rewriteExtra(m); len(extra) != 1 || extra["max_tokens"] != maxRewriteTokens {
		t.Errorf("enable_thinking=false must not leak and must size the cap: %v", extra)
	}
}
