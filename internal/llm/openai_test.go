package llm

import (
	"context"
	"fmt"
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

	answer, err := testProvider(srv.URL).Chat(context.Background(), chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if answer != "hello there" {
		t.Errorf("answer = %q", answer)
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
	answer, err := p.Chat(context.Background(), chatReq())
	if err != nil {
		t.Fatal(err)
	}
	if answer != "ok" || calls.Load() != 2 {
		t.Errorf("answer = %q, calls = %d", answer, calls.Load())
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
	answer, err := testProvider(srv.URL).ChatStream(context.Background(), chatReq(),
		func(d string) { deltas = append(deltas, d) })
	if err != nil {
		t.Fatal(err)
	}
	if answer != "Hello there" {
		t.Errorf("answer = %q", answer)
	}
	if len(deltas) != 3 {
		t.Errorf("deltas = %v", deltas)
	}
}

func TestChatStreamEmptyStreamFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	if _, err := testProvider(srv.URL).ChatStream(context.Background(), chatReq(), nil); err == nil {
		t.Error("expected error for empty stream")
	}
}

func TestConsumeSSESkipsMalformedFrames(t *testing.T) {
	stream := "data: not-json\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n"
	answer, err := consumeSSE(strings.NewReader(stream), nil)
	if err != nil {
		t.Fatal(err)
	}
	if answer != "a" {
		t.Errorf("answer = %q", answer)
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

func TestCheckOpenAINonOpenAIProvider(t *testing.T) {
	// non-openai providers only get a syntax check
	if err := CheckOpenAI(context.Background(), "ollama", "llama3", model.AIModelConfig{}); err != nil {
		t.Errorf("syntax check failed: %v", err)
	}
	if err := CheckOpenAI(context.Background(), "ollama", "", model.AIModelConfig{}); err == nil {
		t.Error("missing model_name should fail syntax check")
	}
}
