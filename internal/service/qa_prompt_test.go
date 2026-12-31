package service

import "testing"

// qaPrompt/rewritePrompt prefer the config-supplied override and fall
// back to the built-in defaults when it is empty or whitespace-only.
func TestQAPromptOverrides(t *testing.T) {
	def := &QAService{}
	if got := def.qaPrompt(); got != qaSystemPrompt {
		t.Errorf("empty config must fall back to the default qa prompt")
	}
	if got := def.rewritePrompt(); got != rewriteSystemPrompt {
		t.Errorf("empty config must fall back to the default rewrite prompt")
	}

	custom := &QAService{deps: Deps{
		QA: QAServiceConfig{SystemPrompt: "custom answer", RewritePrompt: "custom rewrite"},
	}}
	if got := custom.qaPrompt(); got != "custom answer" {
		t.Errorf("qaPrompt() = %q, want override", got)
	}
	if got := custom.rewritePrompt(); got != "custom rewrite" {
		t.Errorf("rewritePrompt() = %q, want override", got)
	}

	blank := &QAService{deps: Deps{QA: QAServiceConfig{SystemPrompt: "  ", RewritePrompt: "\t"}}}
	if got := blank.qaPrompt(); got != qaSystemPrompt {
		t.Errorf("blank config must fall back to the default qa prompt")
	}
	if got := blank.rewritePrompt(); got != rewriteSystemPrompt {
		t.Errorf("blank config must fall back to the default rewrite prompt")
	}
}
