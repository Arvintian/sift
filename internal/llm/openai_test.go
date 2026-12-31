package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

func testProvider(base string) *openAIProvider {
	return newOpenAIEmbedder(&model.AIModel{
		ModelName: "test-model",
		Config:    model.AIModelConfig{APIBase: base, APIKey: "k", Timeout: 5},
	}, 5*time.Second)
}

func chatReq() ChatRequest {
	return ChatRequest{Messages: []model.ChatMessage{{Role: "user", Content: "hi"}}}
}

func TestEmbedHappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("auth header = %q", got)
		}
		fmt.Fprint(w, `{"data":[{"embedding":[0.1,0.2],"index":0}]}`)
	}))
	defer srv.Close()

	vecs, err := testProvider(srv.URL).Embed(context.Background(), []string{"hello"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 1 || len(vecs[0]) != 2 || vecs[0][1] != 0.2 {
		t.Errorf("vecs = %v", vecs)
	}
}

func TestEmbedSendsDimensionsWhenConfigured(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = map[string]any{}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		fmt.Fprint(w, `{"data":[{"embedding":[0.1,0.2],"index":0}]}`)
	}))
	defer srv.Close()

	dim := 512
	p := newOpenAIEmbedder(&model.AIModel{
		ModelName:    "test-model",
		Config:       model.AIModelConfig{APIBase: srv.URL, APIKey: "k"},
		Capabilities: model.ModelCapabilities{VectorDimension: &dim},
	}, 5*time.Second)
	if _, err := p.Embed(context.Background(), []string{"hello"}); err != nil {
		t.Fatal(err)
	}
	if got["dimensions"] != float64(512) {
		t.Errorf("dimensions not sent: %v", got)
	}
	if p.Dimension() != 512 {
		t.Errorf("Dimension() = %d, want 512", p.Dimension())
	}
}

func TestEmbedOmitsDimensionsWhenUnset(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		fmt.Fprint(w, `{"data":[{"embedding":[0.1],"index":0}]}`)
	}))
	defer srv.Close()

	if _, err := testProvider(srv.URL).Embed(context.Background(), []string{"hello"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["dimensions"]; ok {
		t.Errorf("dimensions must be omitted when unset: %v", got)
	}
}

func TestEmbedIncompleteBatchFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"embedding":[0.1],"index":0}]}`) // only 1 of 2
	}))
	defer srv.Close()

	if _, err := testProvider(srv.URL).Embed(context.Background(), []string{"a", "b"}); err == nil {
		t.Error("expected error for incomplete batch")
	}
}

func TestChatHappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"hello there"}}]}`)
	}))
	defer srv.Close()

	res, err := testProvider(srv.URL).Chat(context.Background(), chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "hello there" {
		t.Errorf("answer = %q", res.Content)
	}
}

func TestChatBlockingReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ans","reasoning_content":"think"}}]}`)
	}))
	defer srv.Close()

	res, err := testProvider(srv.URL).Chat(context.Background(), chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "ans" || res.Reasoning != "think" {
		t.Errorf("result = %+v", res)
	}
}

func TestChatRetriesOn500(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, "boom")
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	p := testProvider(srv.URL)
	res, err := p.Chat(context.Background(), chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "ok" || calls.Load() != 2 {
		t.Errorf("answer = %q, calls = %d", res.Content, calls.Load())
	}
}

func TestChatDoesNotRetryOn400(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "bad request")
	}))
	defer srv.Close()

	_, err := testProvider(srv.URL).Chat(context.Background(), chatReq())
	if err == nil {
		t.Fatal("expected error")
	}
	if calls.Load() != 1 {
		t.Errorf("400 must not be retried, calls = %d", calls.Load())
	}
}

func TestChatStreamAssemblesDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Errorf("accept header = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		fmt.Fprint(w, ": keep-alive\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" there\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var deltas []string
	res, err := testProvider(srv.URL).ChatStream(context.Background(), chatReq(),
		func(d string) { deltas = append(deltas, d) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Hello there" {
		t.Errorf("answer = %q", res.Content)
	}
	if len(deltas) != 3 {
		t.Errorf("deltas = %v", deltas)
	}
}

func TestChatStreamReasoningDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"th\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"ink\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ans\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var reasoning []string
	res, err := testProvider(srv.URL).ChatStream(context.Background(), chatReq(),
		nil, func(r string) { reasoning = append(reasoning, r) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "ans" || res.Reasoning != "think" {
		t.Errorf("result = %+v", res)
	}
	if len(reasoning) != 2 {
		t.Errorf("reasoning deltas = %v", reasoning)
	}
}

func TestChatStreamEmptyStreamFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	if _, err := testProvider(srv.URL).ChatStream(context.Background(), chatReq(), nil, nil); err == nil {
		t.Error("expected error for empty stream")
	}
}

func TestConsumeSSESkipsMalformedFrames(t *testing.T) {
	stream := "data: not-json\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n"
	res, err := consumeSSE(strings.NewReader(stream), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "a" {
		t.Errorf("answer = %q", res.Content)
	}
}

func TestRetryHelpers(t *testing.T) {
	if retryable(fmt.Errorf("plain")) {
		t.Error("plain error must not be retryable")
	}
	if !retryable(&retryableError{err: fmt.Errorf("net")}) {
		t.Error("retryableError must be detected")
	}
	if backoffDelay(1) >= backoffDelay(2) {
		t.Error("backoff must grow exponentially")
	}
	// ctx cancellation aborts the backoff sleep
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepCtx(ctx, time.Minute); err == nil {
		t.Error("sleepCtx must honor a cancelled context")
	}
}

func TestCheckOpenAIRequiresModelName(t *testing.T) {
	if err := checkOpenAI(context.Background(), model.ModelTypeChat, "", model.AIModelConfig{}); err == nil {
		t.Error("missing model_name should fail")
	}
}
