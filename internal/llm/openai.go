package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

// sharedClient is one tuned transport reused by every provider instance so
// connections are pooled and kept alive across calls.
var sharedClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

const (
	// maxAttempts is the number of tries for retryable provider failures.
	maxAttempts = 3
	// retryBaseDelay is the base for exponential backoff between attempts.
	retryBaseDelay = 500 * time.Millisecond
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
	return &openAIProvider{cfg: m.Config, model: m.ModelName, client: sharedClient, timeout: timeout}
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
	return p.chatWithStream(ctx, req, nil)
}

// ChatStream implements ChatModel using server-sent events. delta is
// invoked with each content chunk as it arrives; the returned string is the
// full assembled answer.
func (p *openAIProvider) ChatStream(ctx context.Context, req ChatRequest, delta func(string)) (string, error) {
	return p.chatWithStream(ctx, req, delta)
}

func (p *openAIProvider) chatWithStream(ctx context.Context, req ChatRequest, delta func(string)) (string, error) {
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

	if delta != nil {
		return p.postStream(ctx, "/chat/completions", body, delta)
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

// post sends body as JSON to endpoint+path and decodes the JSON response
// into out. Retryable failures (network errors, 429, 5xx, stream read
// errors) are retried with exponential backoff.
func (p *openAIProvider) post(ctx context.Context, path string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	endpoint := normalizeBase(p.cfg.APIBase) + path

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		httpResp, release, err := p.do(ctx, endpoint, payload, false)
		if err == nil {
			err = decodeJSON(httpResp, out)
		}
		release()
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable(err) || attempt == maxAttempts {
			break
		}
		if sleepErr := sleepCtx(ctx, backoffDelay(attempt)); sleepErr != nil {
			return sleepErr
		}
	}
	return lastErr
}

// postStream sends body with stream=true, consumes the SSE response and
// invokes delta with each content chunk. It returns the assembled answer.
// Retrying is limited to connection-level failures (before any delta was
// emitted); once streaming started, errors propagate to the caller.
func (p *openAIProvider) postStream(ctx context.Context, path string, body map[string]any, delta func(string)) (string, error) {
	body["stream"] = true
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	endpoint := normalizeBase(p.cfg.APIBase) + path

	for attempt := 1; ; attempt++ {
		httpResp, release, err := p.do(ctx, endpoint, payload, true)
		if err != nil {
			release()
			if !retryable(err) || attempt == maxAttempts {
				return "", err
			}
			if sleepErr := sleepCtx(ctx, backoffDelay(attempt)); sleepErr != nil {
				return "", sleepErr
			}
			continue
		}
		answer, serr := consumeSSE(httpResp.Body, delta)
		httpResp.Body.Close()
		release()
		if serr != nil {
			return "", serr
		}
		return answer, nil
	}
}

// do executes one HTTP request. On success the caller owns the response
// body and must close it, and must call the returned release function once
// it is done reading the body: when a timeout is configured the request
// context is derived here, and cancelling it early would abort a streaming
// response mid-read. 429/5xx and network errors are retryable.
func (p *openAIProvider) do(ctx context.Context, endpoint string, payload []byte, stream bool) (*http.Response, func(), error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, func() {}, err
	}
	p.setHeaders(req, stream)

	c := p.client
	release := func() {}
	if p.timeout > 0 {
		cctx, cancel := context.WithTimeout(ctx, p.timeout)
		release = cancel
		req = req.WithContext(cctx)
	}

	httpResp, err := c.Do(req)
	if err != nil {
		release()
		return nil, func() {}, &retryableError{err: fmt.Errorf("call %s: %w", endpoint, err)}
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, 1<<20))
		httpResp.Body.Close()
		release()
		err = fmt.Errorf("%s returned %d: %s", endpoint, httpResp.StatusCode, snippet(respBody))
		if isRetryableStatus(httpResp.StatusCode) {
			return nil, func() {}, &retryableError{err: err}
		}
		return nil, func() {}, err
	}
	return httpResp, release, nil
}

func (p *openAIProvider) setHeaders(req *http.Request, stream bool) {
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if p.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	for k, v := range p.cfg.CustomHeaders {
		req.Header.Set(k, v)
	}
}

// decodeJSON buffers and decodes a buffered JSON response body.
func decodeJSON(httpResp *http.Response, out any) error {
	defer httpResp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, 32<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(respBody, out)
}

// consumeSSE reads an OpenAI-style SSE stream, invoking delta with each
// content chunk, and returns the assembled answer.
func consumeSSE(r io.Reader, delta func(string)) (string, error) {
	var sb strings.Builder
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // skip keep-alives / unknown frames
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		if c := chunk.Choices[0].Delta.Content; c != "" {
			sb.WriteString(c)
			if delta != nil {
				delta(c)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", &retryableError{err: fmt.Errorf("read stream: %w", err)}
	}
	if sb.Len() == 0 {
		return "", errors.New("stream ended without any content")
	}
	return sb.String(), nil
}

func isRetryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

// retryableError marks errors worth retrying (network, 429, 5xx).
type retryableError struct{ err error }

func (e *retryableError) Error() string { return e.err.Error() }
func (e *retryableError) Unwrap() error { return e.err }

func retryable(err error) bool {
	var re *retryableError
	return errors.As(err, &re)
}

func backoffDelay(attempt int) time.Duration {
	return retryBaseDelay * time.Duration(1<<(attempt-1))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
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

// checkOpenAI validates a provider/model configuration by probing it live.
// All providers speak the OpenAI protocol; modelType selects the probe call
// (embedding models are probed via /embeddings, everything else via a chat
// completion).
func checkOpenAI(ctx context.Context, modelType, modelName string, cfg model.AIModelConfig) error {
	if modelName == "" {
		return fmt.Errorf("model_name is required")
	}
	kind := model.ModelTypeChat
	if modelType == model.ModelTypeEmbedding {
		kind = model.ModelTypeEmbedding
	}
	return probe(ctx, cfg, modelName, kind)
}
