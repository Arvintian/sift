package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

// openAIProvider implements Embedder/ChatModel against OpenAI-compatible
// HTTP APIs (OpenAI, Azure, DashScope compatible mode, Ollama, vLLM, ...).
type openAIProvider struct {
	cfg     model.AIModelConfig
	model   string
	client  *http.Client
	timeout time.Duration
}

func newOpenAIEmbedder(m *model.AIModel, timeout time.Duration) *openAIProvider {
	return &openAIProvider{cfg: m.Config, model: m.ModelName, client: http.DefaultClient, timeout: timeout}
}

// Embed implements Embedder.
func (p *openAIProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	body := map[string]any{"model": p.model, "input": texts}
	var resp struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := p.post(ctx, "/embeddings", body, &resp); err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for _, d := range resp.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	for i := range out {
		if out[i] == nil {
			return nil, fmt.Errorf("embedding provider returned incomplete batch at index %d", i)
		}
	}
	return out, nil
}

// Dimension is unknown for remote models; 0 means "infer from first result".
func (p *openAIProvider) Dimension() int { return 0 }

// Chat implements ChatModel.
func (p *openAIProvider) Chat(ctx context.Context, req ChatRequest) (string, error) {
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
	}
	body := map[string]any{"model": p.model, "messages": msgs}
	if p.cfg.Temperature != nil {
		body["temperature"] = *p.cfg.Temperature
	}
	if p.cfg.MaxTokens != nil {
		body["max_tokens"] = *p.cfg.MaxTokens
	}
	if p.cfg.TopP != nil {
		body["top_p"] = *p.cfg.TopP
	}
	for k, v := range p.cfg.ExtraParameters {
		body[k] = v
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := p.post(ctx, "/chat/completions", body, &resp); err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("chat provider returned no choices")
	}
	return resp.Choices[0].Message.Content, nil
}

// Name implements Embedder and ChatModel.
func (p *openAIProvider) Name() string { return p.model }

func (p *openAIProvider) post(ctx context.Context, path string, body any, out any) error {
	base := normalizeBase(p.cfg.APIBase)
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}

	endpoint := base + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	for k, v := range p.cfg.CustomHeaders {
		req.Header.Set(k, v)
	}

	c := p.client
	if p.timeout > 0 {
		cctx, cancel := context.WithTimeout(ctx, p.timeout)
		defer cancel()
		req = req.WithContext(cctx)
	}

	httpResp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", endpoint, err)
	}
	defer httpResp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, 32<<20))
	if err != nil {
		return err
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return fmt.Errorf("%s returned %d: %s", endpoint, httpResp.StatusCode, snippet(respBody))
	}
	return json.Unmarshal(respBody, out)
}

func snippet(b []byte) string {
	s := string(b)
	if len(s) > 512 {
		return s[:512] + "..."
	}
	return s
}

var (
	_ Embedder  = (*openAIProvider)(nil)
	_ ChatModel = (*openAIProvider)(nil)
)

// probe performs a minimal validation call used by Check.
func probe(ctx context.Context, cfg model.AIModelConfig, modelName, kind string) error {
	m := &model.AIModel{ModelName: modelName, Config: cfg}
	p := newOpenAIEmbedder(m, cfgTimeout(cfg))
	switch kind {
	case model.ModelTypeEmbedding:
		_, err := p.Embed(ctx, []string{"ping"})
		return err
	default:
		_, err := p.Chat(ctx, ChatRequest{Messages: []model.ChatMessage{{Role: "user", Content: "ping"}}})
		return err
	}
}

func cfgTimeout(cfg model.AIModelConfig) time.Duration {
	if cfg.Timeout > 0 {
		return time.Duration(cfg.Timeout) * time.Second
	}
	return 60 * time.Second
}

// CheckOpenAI validates a provider/model configuration.
func CheckOpenAI(ctx context.Context, provider, modelName string, cfg model.AIModelConfig) error {
	if !strings.HasPrefix(provider, "openai") && provider != "custom" {
		// Only OpenAI-compatible providers are probed live; others pass syntax check.
		if modelName == "" {
			return fmt.Errorf("model_name is required")
		}
		return nil
	}
	return probe(ctx, cfg, modelName, model.ModelTypeChat)
}
