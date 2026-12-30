package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiktoken-go/tokenizer"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// ---------------------------------------------------------------------------
// Fakes and fixtures
// ---------------------------------------------------------------------------

// fakeVectors tracks upserted points per document for pipeline tests.
type fakeVectors struct {
	counts map[string]int // key: datasetID + "/" + documentID
}

func newFakeVectors() *fakeVectors { return &fakeVectors{counts: map[string]int{}} }

func (f *fakeVectors) Upsert(_ context.Context, pts []vector.Point) error {
	for _, p := range pts {
		f.counts[p.DatasetID+"/"+p.DocumentID]++
	}
	return nil
}

func (f *fakeVectors) DeleteByDocument(_ context.Context, datasetID, documentID string) error {
	delete(f.counts, datasetID+"/"+documentID)
	return nil
}

func (f *fakeVectors) DeleteByDataset(_ context.Context, datasetID string) error {
	for k := range f.counts {
		if strings.HasPrefix(k, datasetID+"/") {
			delete(f.counts, k)
		}
	}
	return nil
}

func (f *fakeVectors) Search(_ context.Context, _ string, _ []float32, _ int, _ vector.SearchOptions) ([]vector.Hit, error) {
	return nil, nil
}

func (f *fakeVectors) UpdatePayload(_ context.Context, _, _ string, _ []string, _ map[string]string) error {
	return nil
}

func (f *fakeVectors) Close() error { return nil }

// testEnv bundles a pipeline test fixture: in-memory store, local object
// store, fake vector store and an embed server.
type testEnv struct {
	store   store.Store
	objs    *object.LocalStore
	vectors *fakeVectors
	p       *Pipeline
}

func newTestEnv(t *testing.T, opts Options) *testEnv {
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

	if opts.PollPeriod <= 0 {
		opts.PollPeriod = 10 * time.Millisecond
	}
	if opts.NumWorkers <= 0 {
		opts.NumWorkers = 1
	}
	p := New(st, objs, newFakeVectors(), llm.NewFactory(st), opts,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &testEnv{store: st, objs: objs, vectors: p.vectors.(*fakeVectors), p: p}
}

// seedEmbedModel registers an embedding model backed by an httptest server.
// When fail is true the server responds 500 so embedding calls error out.
func (e *testEnv) seedEmbedModel(t *testing.T, fail bool) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"embedding": []float32{0.1, 0.2}, "index": i}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)

	if err := e.store.SaveModel(context.Background(), &model.AIModel{
		ID: "emb1", Name: "emb", ModelType: model.ModelTypeEmbedding,
		Provider: "custom", ModelName: "emb-1",
		Config:   model.AIModelConfig{APIBase: srv.URL},
		IsActive: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) seedDataset(t *testing.T, denseModelID string) {
	t.Helper()
	now := time.Now()
	if err := e.store.SaveDataset(context.Background(), &model.Dataset{
		ID: "ds1", Name: "ds", DenseModelID: denseModelID,
		Config: model.DatasetConfig{ChunkSize: 512, ChunkOverlap: 50},
		Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

// seedDocument stores content in the object store and registers the document.
func (e *testEnv) seedDocument(t *testing.T, docID, filename, content string) {
	t.Helper()
	path := "datasets/ds1/" + docID + "/" + filename
	if _, err := e.objs.Put(path, strings.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := e.store.SaveDocument(context.Background(), &model.Document{
		ID: docID, DatasetID: "ds1", Title: docID, Filename: filename,
		FilePath: path, Status: model.DocStatusPending,
		Metadata: map[string]any{}, Tags: []string{},
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

// waitDocStatus polls until the document reaches one of the given statuses
// or the timeout expires; it returns the final document.
func (e *testEnv) waitDocStatus(t *testing.T, docID string, timeout time.Duration, want ...string) *model.Document {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		doc, err := e.store.GetDocument(context.Background(), docID)
		if err == nil {
			for _, s := range want {
				if doc.Status == s {
					return doc
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("document %s never reached status %v", docID, want)
	return nil
}

// withCodecDisabled temporarily forces the tiktoken codec to nil so the
// heuristic fallback paths execute.
func withCodecDisabled(t *testing.T) {
	t.Helper()
	orig := tiktokenCodec
	tiktokenCodec = sync.OnceValue(func() tokenizer.Codec { return nil })
	t.Cleanup(func() { tiktokenCodec = orig })
}

// ---------------------------------------------------------------------------
// Chunker
// ---------------------------------------------------------------------------

func TestChunkerShortText(t *testing.T) {
	c := NewChunker(512, 50)
	chunks := c.Chunk("# Intro\nhello world\n\n# Body\nsecond section")
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2: %+v", len(chunks), chunks)
	}
	if chunks[0].SectionTitle != "Intro" || chunks[1].SectionTitle != "Body" {
		t.Errorf("section titles: %q %q", chunks[0].SectionTitle, chunks[1].SectionTitle)
	}
	if !strings.Contains(chunks[0].Content, "hello world") {
		t.Errorf("content: %q", chunks[0].Content)
	}
}

func TestChunkerEmptyText(t *testing.T) {
	if chunks := NewChunker(100, 10).Chunk("   \n\n  "); chunks != nil {
		t.Errorf("empty text should produce no chunks, got %d", len(chunks))
	}
}

func TestChunkerSplitsLongText(t *testing.T) {
	// 100 latin words, chunk size 30, overlap 10 -> step 20 -> ceil windows
	text := strings.Repeat("word ", 100)
	c := NewChunker(30, 10)
	chunks := c.Chunk(text)
	if len(chunks) < 4 {
		t.Fatalf("chunks = %d, want >= 4", len(chunks))
	}
	// every chunk stays within the size budget (± tokenization slack)
	for i, ch := range chunks {
		if n := EstimateTokens(ch.Content); n > 35 {
			t.Errorf("chunk %d has %d tokens", i, n)
		}
	}
}

func TestChunkerCJK(t *testing.T) {
	text := strings.Repeat("中文测试", 50) // 200 CJK runes
	c := NewChunker(60, 10)
	chunks := c.Chunk(text)
	if len(chunks) < 3 {
		t.Fatalf("chunks = %d, want >= 3", len(chunks))
	}
}

func TestChunkerGoldmarkBlocks(t *testing.T) {
	src := "# Guide\n\npara one\n\n## Steps\n\n- first\n- second\n\n```go\nfunc main() {}\n```\n"
	chunks := NewChunker(512, 50).Chunk(src)
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3: %+v", len(chunks), chunks)
	}
	if chunks[0].SectionTitle != "Guide" || !strings.Contains(chunks[0].Content, "para one") {
		t.Errorf("chunk 0: %+v", chunks[0])
	}
	// the list stays one block under the latest heading
	if chunks[1].SectionTitle != "Steps" || !strings.Contains(chunks[1].Content, "first") || !strings.Contains(chunks[1].Content, "second") {
		t.Errorf("chunk 1 (list): %+v", chunks[1])
	}
	if !strings.Contains(chunks[2].Content, "func main") {
		t.Errorf("chunk 2 (code): %+v", chunks[2])
	}
}

func TestNewChunkerDefaults(t *testing.T) {
	c := NewChunker(0, -5)
	if c.ChunkSize != 512 {
		t.Errorf("ChunkSize = %d, want 512", c.ChunkSize)
	}
	if c.ChunkOverlap != 51 {
		t.Errorf("ChunkOverlap = %d, want 51", c.ChunkOverlap)
	}
	c = NewChunker(100, 100)
	if c.ChunkOverlap != 10 {
		t.Errorf("overlap >= size should fall back to size/10, got %d", c.ChunkOverlap)
	}
}

func TestExtractTextMarkdownOnly(t *testing.T) {
	// markdown passes and BOM is stripped
	got, err := ExtractText("a.md", []byte("\ufeff# Title\nhello"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "# Title\nhello" {
		t.Errorf("BOM strip: %q", got)
	}
	if got, err := ExtractText("b.markdown", []byte("# x")); err != nil || got != "# x" {
		t.Errorf("markdown ext: %q %v", got, err)
	}
	// everything else is rejected
	for _, name := range []string{"a.txt", "a.json", "a.csv", "a.pdf", "weird.bin", "noext"} {
		if _, err := ExtractText(name, []byte("anything")); err == nil {
			t.Errorf("%s should be rejected", name)
		}
	}
	// empty / whitespace-only content is rejected
	if _, err := ExtractText("a.md", []byte("   \n  ")); err == nil {
		t.Error("empty markdown should be rejected")
	}
	if _, err := ExtractText("a.md", []byte("\u00a0")); err == nil {
		t.Error("whitespace-only (NBSP) markdown should be rejected")
	}
}

// Lenient CommonMark inputs (goldmark never hard-errors on parse) must
// still chunk into content instead of being dropped.
func TestChunkerLenientMarkdown(t *testing.T) {
	ok := []string{
		"# Title\n\nSome `code` here.\n",
		"# H1\nbody\n## H2\ntext\n#### H4 ##### H5 ###### H6\n",
		"```go\nfunc main() {}\n```\ntext\n~~~\nraw\n~~~\n",
		"#Tight heading degrades to paragraph but is still valid",
		"####### too deep also degrades gracefully",
		"unterminated ``` fence runs to end of document",
		"unbalanced ` backtick is literal text",
	}
	for _, s := range ok {
		if chunks := NewChunker(512, 50).Chunk(s); len(chunks) == 0 {
			t.Errorf("expected chunks for lenient markdown %q", s)
		}
	}
}

// Nested containers must keep their original indentation so chunks stay
// valid Markdown.
func TestChunkerNestedListIndent(t *testing.T) {
	src := "- outer\n  - inner one\n  - inner two\n"
	chunks := NewChunker(512, 50).Chunk(src)
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1: %+v", len(chunks), chunks)
	}
	want := "- outer\n  - inner one\n  - inner two"
	if strings.TrimSpace(chunks[0].Content) != want {
		t.Errorf("content = %q, want %q", chunks[0].Content, want)
	}
}

func TestEstimateTokens(t *testing.T) {
	// cl100k_base: "hello" + " world" = 2 tokens
	if n := EstimateTokens("hello world"); n != 2 {
		t.Errorf("latin words: %d", n)
	}
	// CJK: roughly 1-2 runes per token; the old heuristic gave exactly 4
	n := EstimateTokens("中文测试")
	if n < 2 || n > 6 {
		t.Errorf("CJK tokens out of expected range: %d", n)
	}
	// empty string is zero tokens
	if n := EstimateTokens(""); n != 0 {
		t.Errorf("empty: %d", n)
	}
}

// ---------------------------------------------------------------------------
// Pipeline
// ---------------------------------------------------------------------------

func TestNewDefaults(t *testing.T) {
	st, err := store.NewGormStore(store.GormOptions{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	p := New(st, nil, nil, nil, Options{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if p.maxPending != 1000 {
		t.Errorf("QueueSize default = %d, want 1000", p.maxPending)
	}
	if p.numWorkers != 4 {
		t.Errorf("NumWorkers default = %d, want 4", p.numWorkers)
	}
	if p.batchSz != 10 {
		t.Errorf("BatchSize default = %d, want 10", p.batchSz)
	}
	if p.pollPeriod != 500*time.Millisecond {
		t.Errorf("PollPeriod default = %v, want 500ms", p.pollPeriod)
	}
	if p.lease != 10*time.Minute {
		t.Errorf("Lease default = %v, want 10m", p.lease)
	}
	if p.workerID == "" {
		t.Error("workerID should be set")
	}
}

func TestSubmitEnqueuesJob(t *testing.T) {
	env := newTestEnv(t, Options{})
	ctx := context.Background()
	env.seedDataset(t, "")
	env.seedDocument(t, "doc1", "a.md", "# hi")

	if err := env.p.Submit(ctx, "doc1"); err != nil {
		t.Fatal(err)
	}
	n, err := env.store.CountPendingJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("pending jobs = %d, want 1", n)
	}
}

func TestSubmitQueueFull(t *testing.T) {
	env := newTestEnv(t, Options{QueueSize: 1})
	ctx := context.Background()
	env.seedDataset(t, "")
	env.seedDocument(t, "doc1", "a.md", "# hi")

	if err := env.p.Submit(ctx, "doc1"); err != nil {
		t.Fatal(err)
	}
	// queue is at capacity now
	if err := env.p.Submit(ctx, "doc1"); err == nil {
		t.Error("expected backpressure error when queue is full")
	}
}

func TestWorkerEndToEndSuccess(t *testing.T) {
	env := newTestEnv(t, Options{BatchSize: 1})
	env.seedEmbedModel(t, false)
	env.seedDataset(t, "emb1")
	env.seedDocument(t, "doc1", "a.md", "# Title\n\npara one\n\npara two\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.p.Start(ctx)
	defer env.p.Stop()

	if err := env.p.Submit(ctx, "doc1"); err != nil {
		t.Fatal(err)
	}

	doc := env.waitDocStatus(t, "doc1", 5*time.Second, model.DocStatusCompleted)
	if !strings.Contains(doc.ProgressMsg, "indexed 2 chunks") {
		t.Errorf("progress msg = %q", doc.ProgressMsg)
	}
	chunks, err := env.store.ListChunksByDocument(ctx, "ds1", "doc1")
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Errorf("chunks = %d, want 2", len(chunks))
	}
	if n := env.vectors.counts["ds1/doc1"]; n != 2 {
		t.Errorf("vectors = %d, want 2", n)
	}
	// queue drained
	if n, _ := env.store.CountPendingJobs(ctx); n != 0 {
		t.Errorf("pending jobs after completion = %d, want 0", n)
	}
}

func TestWorkerMarksDocFailedWhenAttemptsExhausted(t *testing.T) {
	env := newTestEnv(t, Options{})
	ctx := context.Background()
	env.seedDataset(t, "")
	// .txt is rejected at extraction; pre-set attempts so the first failure
	// exhausts MaxAttempts without waiting for backoff requeues.
	env.seedDocument(t, "doc1", "a.txt", "not markdown")
	if err := env.store.EnqueueJob(ctx, &model.Job{
		ID: "job1", Type: model.JobTypeIngest, Payload: "doc1",
		MaxAttempts: 3, Attempts: 2,
	}); err != nil {
		t.Fatal(err)
	}

	env.p.Start(ctx)
	defer env.p.Stop()

	doc := env.waitDocStatus(t, "doc1", 5*time.Second, model.DocStatusFailed)
	if !strings.Contains(doc.Status, "failed") {
		t.Errorf("status = %q", doc.Status)
	}
	if doc.ProgressMsg == "" {
		t.Error("failure message should be recorded")
	}
	// no pending jobs left
	if n, _ := env.store.CountPendingJobs(ctx); n != 0 {
		t.Errorf("pending jobs = %d, want 0", n)
	}
}

func TestProcessDocumentGone(t *testing.T) {
	env := newTestEnv(t, Options{})
	// document deleted while queued: job is dropped without error
	if err := env.p.process(context.Background(), "missing"); err != nil {
		t.Errorf("process(missing) = %v, want nil", err)
	}
}

func TestProcessDatasetNotFound(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.seedDocument(t, "doc1", "a.md", "# hi")
	// dataset ds1 was never created
	err := env.p.process(context.Background(), "doc1")
	if err == nil || !strings.Contains(err.Error(), "dataset not found") {
		t.Errorf("process = %v, want dataset not found error", err)
	}
}

func TestProcessExtractionError(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.seedDataset(t, "")
	env.seedDocument(t, "doc1", "notes.txt", "plain text")
	err := env.p.process(context.Background(), "doc1")
	if err == nil || !strings.Contains(err.Error(), "unsupported document type") {
		t.Errorf("process = %v, want unsupported type error", err)
	}
}

func TestProcessEmbedFailure(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.seedEmbedModel(t, true) // server returns 500
	env.seedDataset(t, "emb1")
	env.seedDocument(t, "doc1", "a.md", "# hi\n\nbody")
	err := env.p.process(context.Background(), "doc1")
	if err == nil || !strings.Contains(err.Error(), "embed") {
		t.Errorf("process = %v, want embed error", err)
	}
}

func TestResolveEmbedder(t *testing.T) {
	env := newTestEnv(t, Options{})
	ctx := context.Background()

	// dataset without a dense model
	noModel := &model.Dataset{ID: "ds-none"}
	if _, err := env.p.resolveEmbedder(noModel); err == nil {
		t.Error("expected error for dataset without dense model")
	}

	// unknown model id
	env.seedEmbedModel(t, false)
	bad := &model.Dataset{ID: "ds-bad", DenseModelID: "nope"}
	if _, err := env.p.resolveEmbedder(bad); err == nil {
		t.Error("expected error for unknown model")
	}

	// known model
	good := &model.Dataset{ID: "ds-ok", DenseModelID: "emb1"}
	if _, err := env.p.resolveEmbedder(good); err != nil {
		t.Errorf("resolveEmbedder = %v, want nil", err)
	}
	_ = ctx
}

func TestIndexChunksReplacesStaleIndex(t *testing.T) {
	env := newTestEnv(t, Options{BatchSize: 2})
	env.seedEmbedModel(t, false)
	env.seedDataset(t, "emb1")
	env.seedDocument(t, "doc1", "a.md", "# T\n\none\n\ntwo\n\nthree\n")
	ctx := context.Background()

	// pre-existing stale rows for the same document
	stale := []model.Chunk{
		{ID: "old1", DocumentID: "doc1", DatasetID: "ds1", Content: "stale", Seq: 0},
		{ID: "old2", DocumentID: "doc1", DatasetID: "ds1", Content: "stale", Seq: 1},
	}
	if err := env.store.SaveChunks(ctx, stale); err != nil {
		t.Fatal(err)
	}
	env.vectors.counts["ds1/doc1"] = 2 // simulate stale vectors

	if err := env.p.process(ctx, "doc1"); err != nil {
		t.Fatal(err)
	}
	chunks, err := env.store.ListChunksByDocument(ctx, "ds1", "doc1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chunks {
		if strings.HasPrefix(c.ID, "old") {
			t.Error("stale chunk rows were not replaced")
		}
	}
	if len(chunks) != 3 {
		t.Errorf("chunks = %d, want 3", len(chunks))
	}
	if n := env.vectors.counts["ds1/doc1"]; n != 3 {
		t.Errorf("vectors = %d, want 3 (stale replaced)", n)
	}
}

func TestRemoveIndex(t *testing.T) {
	env := newTestEnv(t, Options{})
	ctx := context.Background()
	if err := env.store.SaveChunks(ctx, []model.Chunk{
		{ID: "c1", DocumentID: "doc1", DatasetID: "ds1", Content: "x", Seq: 0},
	}); err != nil {
		t.Fatal(err)
	}
	env.vectors.counts["ds1/doc1"] = 1

	env.p.removeIndex(ctx, "ds1", "doc1")

	chunks, err := env.store.ListChunksByDocument(ctx, "ds1", "doc1")
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Errorf("chunks = %d, want 0", len(chunks))
	}
	if n := env.vectors.counts["ds1/doc1"]; n != 0 {
		t.Errorf("vectors = %d, want 0", n)
	}
}

func TestSplitLongHeuristicFallback(t *testing.T) {
	withCodecDisabled(t)
	c := NewChunker(30, 10)
	text := strings.Repeat("word ", 100) // 100 heuristic tokens
	segs := c.splitLong(text)
	if len(segs) < 4 {
		t.Fatalf("segments = %d, want >= 4", len(segs))
	}
	for i, seg := range segs {
		if n := heuristicTokens(seg); n > 35 {
			t.Errorf("segment %d has %d tokens", i, n)
		}
	}
	// short text passes through untouched
	if segs := c.splitLong("short text"); len(segs) != 1 || segs[0] != "short text" {
		t.Errorf("short text: %+v", segs)
	}
}

func TestEstimateTokensHeuristicFallback(t *testing.T) {
	withCodecDisabled(t)
	if n := EstimateTokens("hello world"); n != 2 {
		t.Errorf("heuristic latin words = %d, want 2", n)
	}
	if n := EstimateTokens("中文测试"); n != 4 {
		t.Errorf("heuristic CJK runes = %d, want 4", n)
	}
}

func TestWorkerIdlesOnEmptyQueue(t *testing.T) {
	env := newTestEnv(t, Options{PollPeriod: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())

	env.p.Start(ctx)
	// let workers hit the empty-queue idle branch (and RecoverStaleJobs)
	time.Sleep(100 * time.Millisecond)
	env.p.Stop()
	cancel()

	if n, _ := env.store.CountPendingJobs(ctx); n != 0 {
		t.Errorf("pending = %d, want 0", n)
	}
}

func TestSetStatus(t *testing.T) {
	env := newTestEnv(t, Options{})
	env.seedDataset(t, "")
	env.seedDocument(t, "doc1", "a.md", "# hi")

	env.p.setStatus("doc1", model.DocStatusProcessing, "working on it")

	doc, err := env.store.GetDocument(context.Background(), "doc1")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Status != model.DocStatusProcessing || doc.ProgressMsg != "working on it" {
		t.Errorf("status = %q msg = %q", doc.Status, doc.ProgressMsg)
	}
}

// ---------------------------------------------------------------------------
// Ingest cleanup
// ---------------------------------------------------------------------------

// TestIngestCleanupOnMidFlightDeletion verifies that when the document is
// deleted while ingestion is in progress (after the first batch committed),
// no orphaned chunks or vectors are left behind.
func TestIngestCleanupOnMidFlightDeletion(t *testing.T) {
	st, err := store.NewGormStore(store.GormOptions{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	objs, err := object.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	const docID = "doc1"

	// Embed server: the second batch (i.e. after the first batch has been
	// committed) deletes the document mid-ingest.
	batch := 0
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
		batch++
		if batch == 2 {
			_ = st.DeleteDocument(context.Background(), docID)
		}
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"embedding": []float32{0.1, 0.2}, "index": i}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(embedServer.Close)

	if err := st.SaveModel(context.Background(), &model.AIModel{
		ID: "emb1", Name: "emb", ModelType: model.ModelTypeEmbedding,
		Provider: "custom", ModelName: "emb-1",
		Config:   model.AIModelConfig{APIBase: embedServer.URL},
		IsActive: true,
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := st.SaveDataset(context.Background(), &model.Dataset{
		ID: "ds1", Name: "ds", DenseModelID: "emb1",
		Config: model.DatasetConfig{ChunkSize: 30, ChunkOverlap: 10},
		Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ~100 latin words => at least 4 chunks; with batch size 2 that is
	// at least two embed round trips.
	text := bytes.Repeat([]byte("word "), 100)
	if _, err := objs.Put("datasets/ds1/"+docID+"/a.md", bytes.NewReader(text)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDocument(context.Background(), &model.Document{
		ID: docID, DatasetID: "ds1", Title: "a", Filename: "a.md",
		FilePath: "datasets/ds1/" + docID + "/a.md",
		Status:   model.DocStatusPending,
		Metadata: map[string]any{}, Tags: []string{},
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	vs := newFakeVectors()
	p := New(st, objs, vs, llm.NewFactory(st),
		Options{BatchSize: 2, NumWorkers: 1},
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err := p.process(context.Background(), docID); err != nil {
		t.Fatalf("process: %v", err)
	}
	if batch < 2 {
		t.Fatalf("expected at least two embed batches, got %d", batch)
	}

	chunks, err := st.ListChunksByDocument(context.Background(), "ds1", docID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Errorf("orphaned chunks left behind: %d", len(chunks))
	}
	if n := vs.counts["ds1/"+docID]; n != 0 {
		t.Errorf("orphaned vectors left behind: %d", n)
	}
}
