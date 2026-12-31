package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/config"
	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/pipeline"
	"github.com/Arvintian/sift/internal/service"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// ---------------------------------------------------------------------------
// test harness
// ---------------------------------------------------------------------------

// fakeVectors is an in-memory VectorStore for handler tests.
type fakeVectors struct{ points map[string]vector.Point }

func (f *fakeVectors) Upsert(_ context.Context, pts []vector.Point) error {
	for _, p := range pts {
		f.points[p.DatasetID+"/"+p.ID] = p
	}
	return nil
}
func (f *fakeVectors) DeleteByDocument(_ context.Context, dsID, docID string) error {
	for k, p := range f.points {
		if p.DatasetID == dsID && p.DocumentID == docID {
			delete(f.points, k)
		}
	}
	return nil
}
func (f *fakeVectors) DeleteByDataset(_ context.Context, dsID string) error {
	for k, p := range f.points {
		if p.DatasetID == dsID {
			delete(f.points, k)
		}
	}
	return nil
}
func (f *fakeVectors) UpdatePayload(_ context.Context, dsID, docID string, tags []string, meta map[string]string) error {
	return nil
}
func (f *fakeVectors) Search(_ context.Context, dsID string, _ []float32, topK int, _ vector.SearchOptions) ([]vector.Hit, error) {
	var out []vector.Hit
	for _, p := range f.points {
		if p.DatasetID == dsID {
			out = append(out, vector.Hit{ChunkID: p.ChunkID, Score: 1})
		}
	}
	if topK > 0 && len(out) > topK {
		out = out[:topK]
	}
	return out, nil
}
func (f *fakeVectors) Close() error { return nil }

var _ vector.VectorStore = (*fakeVectors)(nil)

type testEnv struct {
	engine   *gin.Engine
	store    store.Store
	vectors  *fakeVectors
	objects  object.ObjectStore
	services *service.Services
	factory  *llm.FactoryImpl
	token    string
}

func newTestEnv(t *testing.T, token string) *testEnv {
	t.Helper()
	st, err := store.NewGormStore(store.GormOptions{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	objs, err := object.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vecs := &fakeVectors{points: map[string]vector.Point{}}
	factory := llm.NewFactory(st)
	logger := testLogger()
	// pipeline is built but never started: Submit only enqueues jobs
	pipe := pipeline.New(st, objs, vecs, factory, pipeline.Options{}, logger)

	cfg := config.Default()
	cfg.API.Token = token

	svcs := service.New(service.Deps{
		Store: st, Vectors: vecs, Objects: objs, LLM: factory,
		Pipeline: pipe, Logger: logger, MaxTopK: 50, SearchMultiplier: 4,
	})
	srv := New(cfg, svcs, logger)
	return &testEnv{engine: srv.Engine(), store: st, vectors: vecs, objects: objs, services: svcs, factory: factory, token: token}
}

// do performs a request against the test engine with optional bearer token.
func (e *testEnv) do(t *testing.T, method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	return w
}

func (e *testEnv) doJSON(t *testing.T, method, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = bytes.NewReader(b)
	}
	return e.do(t, method, path, body, "application/json")
}

// uploadFile posts a multipart document upload.
func (e *testEnv) uploadFile(t *testing.T, datasetID, filename, content string, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(fw, content)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	mw.Close()
	return e.do(t, "POST", "/api/v1/datasets/"+datasetID+"/documents", &buf, mw.FormDataContentType())
}

func createDataset(t *testing.T, e *testEnv, name string) string {
	t.Helper()
	w := e.doJSON(t, "POST", "/api/v1/datasets", map[string]any{"name": name})
	if w.Code != http.StatusCreated {
		t.Fatalf("create dataset: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data model.Dataset `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Data.ID
}

// stubLLM serves OpenAI-compatible /embeddings and /chat/completions,
// including SSE streaming for chat.
func stubLLM(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/embeddings":
			fmt.Fprint(w, `{"data":[{"embedding":[0.1,0.2,0.3],"index":0}]}`)
		case "/chat/completions":
			var req struct {
				Stream bool `json:"stream"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"th\"}}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"st\"}}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ream\"}}]}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"stub answer","reasoning_content":"why"}}]}`)
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
}

// saveModelWithBase persists a model pointing at the stub LLM server.
func saveModelWithBase(t *testing.T, e *testEnv, base, id, modelType string, isDefault bool) {
	t.Helper()
	m := &model.AIModel{
		ID: id, Name: id, ModelType: modelType, Provider: "openai", ModelName: "stub",
		Config: model.AIModelConfig{APIKey: "k", APIBase: base, Timeout: 5},
		Status: "active", IsActive: true, IsDefault: isDefault,
	}
	if err := e.store.SaveModel(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// health & auth wiring
// ---------------------------------------------------------------------------

func TestHealthIsPublic(t *testing.T) {
	e := newTestEnv(t, "secret")
	if w := e.do(t, "GET", "/health", nil, ""); w.Code != http.StatusOK {
		t.Errorf("health = %d", w.Code)
	}
}

func TestAuthEnforcedOnAPIGroup(t *testing.T) {
	e := newTestEnv(t, "secret")

	// no token
	req := httptest.NewRequest("GET", "/api/v1/models", nil)
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("missing token = %d, want 401", w.Code)
	}

	// wrong token
	req = httptest.NewRequest("GET", "/api/v1/models", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	w = httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("wrong token = %d, want 401", w.Code)
	}
}

// ---------------------------------------------------------------------------
// models
// ---------------------------------------------------------------------------

func TestModelHandlers(t *testing.T) {
	e := newTestEnv(t, "")

	// create: validation error
	w := e.doJSON(t, "POST", "/api/v1/models", map[string]any{"name": "x"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid create = %d", w.Code)
	}

	// create: ok
	w = e.doJSON(t, "POST", "/api/v1/models", map[string]any{
		"name": "gpt", "model_type": "chat", "provider": "openai", "model_name": "gpt-4o",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Data model.AIModel `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &created)
	id := created.Data.ID

	// list
	w = e.doJSON(t, "GET", "/api/v1/models?model_type=chat", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "gpt") {
		t.Errorf("list = %d %s", w.Code, w.Body.String())
	}

	// get
	if w := e.doJSON(t, "GET", "/api/v1/models/"+id, nil); w.Code != http.StatusOK {
		t.Errorf("get = %d", w.Code)
	}
	if w := e.doJSON(t, "GET", "/api/v1/models/missing", nil); w.Code != http.StatusNotFound {
		t.Errorf("get missing = %d, want 404", w.Code)
	}

	// update
	name := "renamed"
	w = e.doJSON(t, "PUT", "/api/v1/models/"+id, map[string]any{"name": name})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), name) {
		t.Errorf("update = %d %s", w.Code, w.Body.String())
	}

	// check: live probe against a stub OpenAI-compatible endpoint
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"pong"}}]}`)
	}))
	defer stub.Close()
	w = e.doJSON(t, "POST", "/api/v1/models/check", map[string]any{
		"model_name": "llama3",
		"config":     map[string]any{"api_base": stub.URL},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"valid":true`) {
		t.Errorf("check = %d %s", w.Code, w.Body.String())
	}

	// upsert creates then updates
	body := map[string]any{"model_type": "embedding", "provider": "openai", "model_name": "emb"}
	if w := e.doJSON(t, "POST", "/api/v1/models/upsert", body); !strings.Contains(w.Body.String(), "created") {
		t.Errorf("upsert create = %s", w.Body.String())
	}
	if w := e.doJSON(t, "POST", "/api/v1/models/upsert", body); !strings.Contains(w.Body.String(), "updated") {
		t.Errorf("upsert update = %s", w.Body.String())
	}

	// delete
	if w := e.doJSON(t, "DELETE", "/api/v1/models/"+id, nil); w.Code != http.StatusOK {
		t.Errorf("delete = %d", w.Code)
	}
	if w := e.doJSON(t, "DELETE", "/api/v1/models/"+id, nil); w.Code != http.StatusNotFound {
		t.Errorf("delete missing = %d, want 404", w.Code)
	}
}

// ---------------------------------------------------------------------------
// datasets
// ---------------------------------------------------------------------------

func TestDatasetHandlers(t *testing.T) {
	e := newTestEnv(t, "")

	if w := e.doJSON(t, "POST", "/api/v1/datasets", map[string]any{}); w.Code != http.StatusBadRequest {
		t.Errorf("create without name = %d", w.Code)
	}
	id := createDataset(t, e, "docs")

	if w := e.doJSON(t, "GET", "/api/v1/datasets", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "docs") {
		t.Errorf("list = %d", w.Code)
	}
	if w := e.doJSON(t, "GET", "/api/v1/datasets/"+id, nil); w.Code != http.StatusOK {
		t.Errorf("get = %d", w.Code)
	}
	name := "docs2"
	if w := e.doJSON(t, "PUT", "/api/v1/datasets/"+id, map[string]any{"name": name}); !strings.Contains(w.Body.String(), name) {
		t.Errorf("update = %s", w.Body.String())
	}

	// stats
	w := e.doJSON(t, "GET", "/api/v1/datasets/"+id+"/stats", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "total_documents") {
		t.Errorf("stats = %d %s", w.Code, w.Body.String())
	}

	// 404 paths
	if w := e.doJSON(t, "GET", "/api/v1/datasets/missing", nil); w.Code != http.StatusNotFound {
		t.Errorf("get missing = %d", w.Code)
	}

	if w := e.doJSON(t, "DELETE", "/api/v1/datasets/"+id, nil); w.Code != http.StatusOK {
		t.Errorf("delete = %d", w.Code)
	}
}

// ---------------------------------------------------------------------------
// documents
// ---------------------------------------------------------------------------

func TestDocumentHandlers(t *testing.T) {
	e := newTestEnv(t, "")
	did := createDataset(t, e, "docs")

	// upload
	w := e.uploadFile(t, did, "notes.md", "# hello\n\ncontent", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", w.Code, w.Body.String())
	}
	var up struct {
		Data service.UploadResponse `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &up)
	docID := up.Data.DocumentID
	if docID == "" || up.Data.Status != model.DocStatusPending {
		t.Errorf("upload resp: %+v", up.Data)
	}

	// upload without file part
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("title", "x")
	mw.Close()
	if w := e.do(t, "POST", "/api/v1/datasets/"+did+"/documents", &buf, mw.FormDataContentType()); w.Code != http.StatusBadRequest {
		t.Errorf("upload without file = %d", w.Code)
	}

	// list
	w = e.doJSON(t, "GET", "/api/v1/datasets/"+did+"/documents", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "notes") {
		t.Errorf("list = %d %s", w.Code, w.Body.String())
	}

	// get / patch
	if w := e.doJSON(t, "GET", "/api/v1/datasets/"+did+"/documents/"+docID, nil); w.Code != http.StatusOK {
		t.Errorf("get = %d", w.Code)
	}
	w = e.doJSON(t, "PATCH", "/api/v1/datasets/"+did+"/documents/"+docID, map[string]any{
		"tags": []string{"t1"}, "metadata": map[string]any{"k": "v"},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "t1") {
		t.Errorf("patch = %d %s", w.Code, w.Body.String())
	}

	// reindex while processing -> 409
	e.store.UpdateDocument(context.Background(), docID, func(d *model.Document) {
		d.Status = model.DocStatusProcessing
	})
	if w := e.doJSON(t, "POST", "/api/v1/datasets/"+did+"/documents/"+docID+"/reindex", nil); w.Code != http.StatusConflict {
		t.Errorf("reindex while processing = %d, want 409", w.Code)
	}
	e.store.UpdateDocument(context.Background(), docID, func(d *model.Document) {
		d.Status = model.DocStatusCompleted
	})
	if w := e.doJSON(t, "POST", "/api/v1/datasets/"+did+"/documents/"+docID+"/reindex", nil); w.Code != http.StatusOK {
		t.Errorf("reindex = %d", w.Code)
	}

	// batch delete with one processing document -> partial result
	w2 := e.uploadFile(t, did, "second.md", "more", nil)
	var up2 struct {
		Data service.UploadResponse `json:"data"`
	}
	json.Unmarshal(w2.Body.Bytes(), &up2)
	e.store.UpdateDocument(context.Background(), up2.Data.DocumentID, func(d *model.Document) {
		d.Status = model.DocStatusProcessing
	})
	w = e.doJSON(t, "POST", "/api/v1/datasets/"+did+"/documents/batch-delete", map[string]any{
		"document_ids": []string{docID, up2.Data.DocumentID, "ghost"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("batch-delete = %d %s", w.Code, w.Body.String())
	}
	var bd struct {
		Data service.BatchDeleteResult `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &bd)
	if bd.Data.Deleted != 2 || len(bd.Data.Failed) != 1 {
		t.Errorf("batch result: %+v", bd.Data)
	}

	// delete remaining
	if w := e.doJSON(t, "DELETE", "/api/v1/datasets/"+did+"/documents/"+up2.Data.DocumentID, nil); w.Code != http.StatusConflict {
		t.Errorf("delete processing = %d, want 409", w.Code)
	}
}

// ---------------------------------------------------------------------------
// search / qa / generate
// ---------------------------------------------------------------------------

// seedIndexedDocument creates a dataset with an embedding model and a
// fully indexed document (chunk row + vector point).
func seedIndexedDocument(t *testing.T, e *testEnv, llmBase string) (datasetID, docID string) {
	t.Helper()
	saveModelWithBase(t, e, llmBase, "emb1", model.ModelTypeEmbedding, true)

	did := createDataset(t, e, "kb")
	if err := e.store.UpdateDataset(context.Background(), did, func(d *model.Dataset) {
		d.DenseModelID = "emb1"
	}); err != nil {
		t.Fatal(err)
	}

	w := e.uploadFile(t, did, "a.md", "# title\n\nbody text", nil)
	var up struct {
		Data service.UploadResponse `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &up)
	docID = up.Data.DocumentID

	if err := e.store.SaveChunks(context.Background(), []model.Chunk{
		{ID: "chk1", DocumentID: docID, DatasetID: did, Content: "body text"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.vectors.Upsert(context.Background(), []vector.Point{
		{ID: "chk1", DatasetID: did, DocumentID: docID, ChunkID: "chk1", Vectors: []float32{0.1, 0.2, 0.3}},
	}); err != nil {
		t.Fatal(err)
	}
	return did, docID
}

func TestSearchHandler(t *testing.T) {
	e := newTestEnv(t, "")
	llm := stubLLM(t)
	defer llm.Close()
	did, _ := seedIndexedDocument(t, e, llm.URL)

	// missing query
	w := e.doJSON(t, "POST", "/api/v1/search", map[string]any{"dataset_id": did})
	if w.Code != http.StatusBadRequest {
		t.Errorf("empty query = %d", w.Code)
	}
	// unknown dataset
	w = e.doJSON(t, "POST", "/api/v1/search", map[string]any{"query": "q", "dataset_id": "nope"})
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown dataset = %d", w.Code)
	}
	// real search
	w = e.doJSON(t, "POST", "/api/v1/search", map[string]any{"query": "q", "dataset_id": did, "top_k": 5})
	if w.Code != http.StatusOK {
		t.Fatalf("search = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "body text") {
		t.Errorf("search missed chunk: %s", w.Body.String())
	}
}

func TestQAHandlerAndStreaming(t *testing.T) {
	e := newTestEnv(t, "")
	llm := stubLLM(t)
	defer llm.Close()
	saveModelWithBase(t, e, llm.URL, "chat1", model.ModelTypeChat, true)

	did, _ := seedIndexedDocument(t, e, llm.URL)
	if err := e.store.UpdateDataset(context.Background(), did, func(d *model.Dataset) {
		d.AnalysisModelID = strPtr("chat1")
	}); err != nil {
		t.Fatal(err)
	}

	// missing query
	w := e.doJSON(t, "POST", "/api/v1/qa", map[string]any{"dataset_id": did})
	if w.Code != http.StatusBadRequest {
		t.Errorf("empty query = %d", w.Code)
	}

	// blocking answer
	w = e.doJSON(t, "POST", "/api/v1/qa", map[string]any{"query": "q", "dataset_id": did})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "stub answer") {
		t.Errorf("qa = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"reasoning":"why"`) {
		t.Errorf("blocking qa missing reasoning: %s", w.Body.String())
	}

	// streaming answer via SSE
	w = e.doJSON(t, "POST", "/api/v1/qa", map[string]any{"query": "q", "dataset_id": did, "stream": true})
	if w.Code != http.StatusOK {
		t.Fatalf("qa stream = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type = %q", ct)
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: delta") || !strings.Contains(body, "stream") {
		t.Errorf("missing delta events: %s", body)
	}
	if !strings.Contains(body, "event: reasoning") || !strings.Contains(body, `"reasoning":"th"`) {
		t.Errorf("missing reasoning events: %s", body)
	}
	// the stub streams "st"+"ream"; the done event carries the assembled text
	if !strings.Contains(body, "event: done") || !strings.Contains(body, `"answer":"stream"`) {
		t.Errorf("missing done event: %s", body)
	}
}

func strPtr(s string) *string { return &s }

// multiTurnStub captures every provider call so tests can assert the
// rewrite -> retrieve -> answer flow.
type multiTurnStub struct {
	t        *testing.T
	mu       sync.Mutex
	embeds   []string              // inputs sent to /embeddings
	chats    [][]model.ChatMessage // messages of each /chat/completions call
	isStream []bool
	thinking []*bool // enable_thinking flag of each /chat/completions call
}

func (s *multiTurnStub) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input          []string            `json:"input"`
			Stream         bool                `json:"stream"`
			Messages       []model.ChatMessage `json:"messages"`
			EnableThinking *bool               `json:"enable_thinking"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/embeddings":
			if len(body.Input) > 0 {
				s.mu.Lock()
				s.embeds = append(s.embeds, body.Input[0])
				s.mu.Unlock()
			}
			fmt.Fprint(w, `{"data":[{"embedding":[0.1,0.2,0.3],"index":0}]}`)
		case "/chat/completions":
			req := body
			s.mu.Lock()
			s.chats = append(s.chats, req.Messages)
			s.isStream = append(s.isStream, req.Stream)
			s.thinking = append(s.thinking, req.EnableThinking)
			s.mu.Unlock()

			// rewrite calls are recognized by their system prompt
			isRewrite := len(req.Messages) > 0 &&
				strings.Contains(req.Messages[0].Content, "query rewriter")
			if isRewrite {
				fmt.Fprint(w, `{"choices":[{"message":{"content":"sift supported vector databases"}}]}`)
				return
			}
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"follow-up answer\"}}]}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"follow-up answer"}}]}`)
		default:
			w.WriteHeader(404)
		}
	})
}

func TestQAMultiTurnFollowUp(t *testing.T) {
	e := newTestEnv(t, "")
	stub := &multiTurnStub{t: t}
	srv := httptest.NewServer(stub.handler())
	defer srv.Close()

	saveModelWithBase(t, e, srv.URL, "chat1", model.ModelTypeChat, true)
	// Declare thinking support so the rewrite call must force it off.
	if err := e.store.UpdateModel(context.Background(), "chat1", func(m *model.AIModel) {
		on := true
		m.Config.EnableThinking = &on
	}); err != nil {
		t.Fatal(err)
	}

	// seedIndexedDocument creates dataset "kb" with emb1, a document,
	// chunks and vectors; QA runs against that same dataset.
	did, _ := seedIndexedDocument(t, e, srv.URL)
	if err := e.store.UpdateDataset(context.Background(), did, func(d *model.Dataset) {
		d.AnalysisModelID = strPtr("chat1")
	}); err != nil {
		t.Fatal(err)
	}

	// first turn: no history -> no rewrite call, retrieval uses raw query
	w := e.doJSON(t, "POST", "/api/v1/qa", map[string]any{
		"query": "sift 用什么向量库", "dataset_id": did,
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "follow-up answer") {
		t.Fatalf("turn 1 = %d %s", w.Code, w.Body.String())
	}
	stub.mu.Lock()
	if len(stub.chats) != 1 {
		t.Errorf("turn 1: expected no rewrite call, chats = %d", len(stub.chats))
	}
	if len(stub.embeds) != 1 || stub.embeds[0] != "sift 用什么向量库" {
		t.Errorf("turn 1 embeds = %v", stub.embeds)
	}
	stub.embeds, stub.chats, stub.thinking = nil, nil, nil
	stub.mu.Unlock()

	// second turn: follow-up with history -> rewrite + retrieval on
	// rewritten query + history included in the answer prompt
	w = e.doJSON(t, "POST", "/api/v1/qa", map[string]any{
		"query":      "那它还支持 MySQL 吗",
		"dataset_id": did,
		"chat_history": []model.ChatMessage{
			{Role: "user", Content: "sift 用什么向量库"},
			{Role: "assistant", Content: "sift 目前只支持 qdrant", ReasoningContent: "思考:qdrant"},
		},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "follow-up answer") {
		t.Fatalf("turn 2 = %d %s", w.Code, w.Body.String())
	}

	stub.mu.Lock()
	// call 1 = rewrite, call 2 = answer
	if len(stub.chats) != 2 {
		t.Fatalf("expected rewrite + answer calls, got %d", len(stub.chats))
	}
	if !strings.Contains(stub.chats[0][0].Content, "query rewriter") {
		t.Errorf("first call is not the rewriter: %+v", stub.chats[0])
	}
	// answer prompt must contain the history and the retrieved context
	var allContent strings.Builder
	for _, m := range stub.chats[1] {
		allContent.WriteString(m.Role + ":" + m.Content + "\n")
	}
	if !strings.Contains(allContent.String(), "sift 目前只支持 qdrant") {
		t.Error("answer prompt missing conversation history")
	}
	if !strings.Contains(allContent.String(), "Context:") || !strings.Contains(allContent.String(), "body text") {
		t.Error("answer prompt missing retrieved context")
	}
	// prefix-cache layout: history turns must be verbatim (matching what
	// clients echo back) and the final message must be the raw query, not a
	// context+question merge.
	answerMsgs := stub.chats[1]
	if last := answerMsgs[len(answerMsgs)-1]; last.Role != "user" || last.Content != "那它还支持 MySQL 吗" {
		t.Errorf("answer prompt last message is not the raw query: %+v", last)
	}
	if h := answerMsgs[1]; h.Role != "user" || h.Content != "sift 用什么向量库" {
		t.Errorf("answer prompt history user message not verbatim: %+v", h)
	}
	// echoed reasoning must reach the LLM so the next turn sees the full
	// previous thinking
	if a := answerMsgs[2]; a.ReasoningContent != "思考:qdrant" {
		t.Errorf("history reasoning_content not forwarded to LLM: %+v", a)
	}
	// retrieval must have used the rewritten standalone query
	if len(stub.embeds) != 1 || stub.embeds[0] != "sift supported vector databases" {
		t.Errorf("embeds after rewrite = %v", stub.embeds)
	}
	// thinking mode: rewrite_thinking is unset, so the rewrite call sends
	// no parameter (provider default applies) while the answer call keeps
	// the model-level enable_thinking=true.
	if len(stub.thinking) != 2 {
		t.Fatalf("expected 2 chat calls with thinking flags, got %d", len(stub.thinking))
	}
	// rewrite_thinking unset → no per-call override: the rewrite call
	// inherits the model-level enable_thinking=true.
	if stub.thinking[0] == nil || !*stub.thinking[0] {
		t.Errorf("rewrite call must inherit model-level enable_thinking=true, got %v", stub.thinking[0])
	}
	if stub.thinking[1] == nil || !*stub.thinking[1] {
		t.Errorf("answer call must keep enable_thinking=true, got %v", stub.thinking[1])
	}
	stub.mu.Unlock()

	// RewriteThinking=false independently overrides the rewrite call
	// (model-level stays true); the answer call is unaffected.
	if err := e.store.UpdateModel(context.Background(), "chat1", func(m *model.AIModel) {
		off := false
		m.Config.RewriteThinking = &off
	}); err != nil {
		t.Fatal(err)
	}
	e.factory.Invalidate("chat1") // direct store writes bypass the service layer
	stub.mu.Lock()
	stub.embeds, stub.chats, stub.thinking = nil, nil, nil
	stub.mu.Unlock()
	w = e.doJSON(t, "POST", "/api/v1/qa", map[string]any{
		"query":      "那它还支持 MySQL 吗",
		"dataset_id": did,
		"chat_history": []model.ChatMessage{
			{Role: "user", Content: "sift 用什么向量库"},
			{Role: "assistant", Content: "sift 目前只支持 qdrant"},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("turn 3 = %d %s", w.Code, w.Body.String())
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.thinking) != 2 {
		t.Fatalf("expected 2 chat calls, got %d", len(stub.thinking))
	}
	if stub.thinking[0] == nil || *stub.thinking[0] {
		t.Errorf("rewrite call must honor rewrite_thinking=false, got %v", stub.thinking[0])
	}
	if stub.thinking[1] == nil || !*stub.thinking[1] {
		t.Errorf("answer call must keep enable_thinking=true, got %v", stub.thinking[1])
	}
}

func TestQAMultiTurnRewriteFailureFallsBack(t *testing.T) {
	e := newTestEnv(t, "")
	// LLM that fails every chat call (rewrite included) but serves embeddings
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/embeddings" {
			fmt.Fprint(w, `{"data":[{"embedding":[0.1],"index":0}]}`)
			return
		}
		w.WriteHeader(500)
		fmt.Fprint(w, "down")
	}))
	defer srv.Close()

	saveModelWithBase(t, e, srv.URL, "emb1", model.ModelTypeEmbedding, true)
	// chat model unreachable: rewrite fails, answer also fails -> 500
	did := createDataset(t, e, "kb")
	if err := e.store.UpdateDataset(context.Background(), did, func(d *model.Dataset) {
		d.DenseModelID = "emb1"
		d.AnalysisModelID = strPtr("chat1")
	}); err != nil {
		t.Fatal(err)
	}
	// chat1 must exist but point at the broken server
	saveModelWithBase(t, e, srv.URL, "chat1", model.ModelTypeChat, false)

	// rewrite failure alone must not break retrieval; here the final answer
	// also fails, so we expect a masked 500 rather than a hang
	w := e.doJSON(t, "POST", "/api/v1/qa", map[string]any{
		"query":        "那它呢",
		"dataset_id":   did,
		"chat_history": []model.ChatMessage{{Role: "user", Content: "prev"}},
	})
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected 500 when provider is down, got %d", w.Code)
	}
}
