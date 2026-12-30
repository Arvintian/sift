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
}

// Embedder embeds texts into vectors.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Dimension() int
	Name() string
}

// ChatModel performs chat completions.
type ChatModel interface {
	Chat(ctx context.Context, req ChatRequest) (string, error)
	// ChatStream performs a streaming chat completion, invoking delta for
	// each content chunk as it arrives. It returns the full answer.
	ChatStream(ctx context.Context, req ChatRequest, delta func(string)) (string, error)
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
