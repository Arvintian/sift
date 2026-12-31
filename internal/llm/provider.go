// Package llm provides embedding and chat model providers.
package llm

import (
	"context"
	"strings"

	"github.com/Arvintian/sift/internal/model"
)

// ChatRequest is a chat completion request.
type ChatRequest struct {
	Messages []model.ChatMessage
	// Extra holds per-call body parameters merged over the model-level
	// configuration (extra_parameters included), e.g. forcing a rewrite
	// call into non-thinking mode. Only set keys the target provider is
	// known to accept.
	Extra map[string]any
}

// Embedder embeds texts into vectors.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Dimension() int
	Name() string
}

// ChatResult is the outcome of a chat completion.
type ChatResult struct {
	Content string
	// Reasoning holds the model's thinking text when it emits one
	// (streaming: accumulated from deltas; blocking: from the response).
	Reasoning string
}

// ChatModel performs chat completions.
type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (*ChatResult, error)
	// ChatStream performs a streaming chat completion, invoking onDelta
	// for each answer chunk and onReasoning for each thinking chunk as
	// they arrive (either may be nil). It returns the full result.
	ChatStream(ctx context.Context, req ChatRequest, onDelta func(string), onReasoning func(string)) (*ChatResult, error)
	Name() string
}

// Factory resolves model records into provider clients. Implementations cache
// clients per model ID.
type Factory interface {
	Embedder(modelID string) (Embedder, error)
	ChatModel(modelID string) (ChatModel, error)
	Check(ctx context.Context, provider, modelName string, cfg model.AIModelConfig) error
}

// normalizeBase trims a trailing slash from an API base URL.
func normalizeBase(base string) string {
	return strings.TrimRight(base, "/")
}
