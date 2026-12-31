package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/pipeline"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// fakeVectors is an in-memory VectorStore for tests.
type fakeVectors struct {
	points map[string]vector.Point // key: datasetID + "/" + id
}

func newFakeVectors() *fakeVectors { return &fakeVectors{points: map[string]vector.Point{}} }

func (f *fakeVectors) Upsert(_ context.Context, pts []vector.Point) error {
	for _, p := range pts {
		f.points[p.DatasetID+"/"+p.ID] = p
	}
	return nil
}

func (f *fakeVectors) DeleteByDocument(_ context.Context, datasetID, documentID string) error {
	for k, p := range f.points {
		if p.DatasetID == datasetID && p.DocumentID == documentID {
			delete(f.points, k)
		}
	}
	return nil
}

func (f *fakeVectors) DeleteByDataset(_ context.Context, datasetID string) error {
	for k, p := range f.points {
		if p.DatasetID == datasetID {
			delete(f.points, k)
		}
	}
	return nil
}

func (f *fakeVectors) UpdatePayload(_ context.Context, datasetID, documentID string, tags []string, metadata map[string]string) error {
	for k, p := range f.points {
		if p.DatasetID == datasetID && p.DocumentID == documentID {
			p.Tags = tags
			p.Metadata = metadata
			f.points[k] = p
		}
	}
	return nil
}

func (f *fakeVectors) Search(_ context.Context, datasetID string, _ []float32, topK int, _ vector.SearchOptions) ([]vector.Hit, error) {
	var out []vector.Hit
	for _, p := range f.points {
		if p.DatasetID == datasetID {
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

func newDeps(t *testing.T) Deps {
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
	// pipeline is constructed but never started: Submit only enqueues.
	pipe := pipeline.New(st, objs, newFakeVectors(), llm.NewFactory(st),
		pipeline.Options{NumWorkers: 1}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	return Deps{
		Store:            st,
		Vectors:          newFakeVectors(),
		Objects:          objs,
		LLM:              llm.NewFactory(st),
		Pipeline:         pipe,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxTopK:          50,
		SearchMultiplier: 4,
	}
}

// ---------------------------------------------------------------------------
// models
// ---------------------------------------------------------------------------

func TestModelServiceCreateValidation(t *testing.T) {
	svc := New(newDeps(t))
	ctx := context.Background()

	if _, err := svc.Models.Create(ctx, &CreateRequest{Name: "", ModelType: "chat", ModelName: "x"}); err == nil {
		t.Error("missing name should fail")
	}
	if _, err := svc.Models.Create(ctx, &CreateRequest{Name: "n", ModelType: "bogus", ModelName: "x"}); err == nil {
		t.Error("invalid model_type should fail")
	}
	m, err := svc.Models.Create(ctx, &CreateRequest{
		Name: "gpt", ModelType: model.ModelTypeChat, Provider: "openai", ModelName: "gpt-4o",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || !m.IsActive || m.Status != "active" {
		t.Errorf("created model: %+v", m)
	}
}

func TestModelServiceUpsertCreatesThenUpdates(t *testing.T) {
	svc := New(newDeps(t))
	ctx := context.Background()

	res, err := svc.Models.Upsert(ctx, &UpsertRequest{
		ModelType: model.ModelTypeEmbedding, Provider: "openai", ModelName: "emb",
		Config: model.AIModelConfig{APIBase: "https://x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "created" {
		t.Errorf("action = %s", res.Action)
	}

	res, err = svc.Models.Upsert(ctx, &UpsertRequest{
		ModelType: model.ModelTypeEmbedding, Provider: "openai", ModelName: "emb",
		Config: model.AIModelConfig{APIBase: "https://x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "updated" || res.Model.ID != res.Model.ID {
		t.Errorf("second upsert: %+v", res)
	}
}

func TestModelServiceGetNotFound(t *testing.T) {
	svc := New(newDeps(t))
	_, err := svc.Models.Get(context.Background(), "missing")
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 404 {
		t.Errorf("err = %v", err)
	}
}

// ---------------------------------------------------------------------------
// datasets
// ---------------------------------------------------------------------------

func TestDatasetServiceCreateDefaults(t *testing.T) {
	svc := New(newDeps(t))
	d, err := svc.Datasets.Create(context.Background(), &CreateDatasetRequest{Name: "ds"})
	if err != nil {
		t.Fatal(err)
	}
	// unset config falls back to system defaults
	if d.Config.ChunkSize != 1024 || d.Config.ChunkOverlap != 128 {
		t.Errorf("config defaults: %+v", d.Config)
	}
	if _, err := svc.Datasets.Create(context.Background(), &CreateDatasetRequest{}); err == nil {
		t.Error("missing name should fail")
	}
}

func TestDatasetServiceDeleteCascades(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, err := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	if err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ID: "doc_1", DatasetID: d.ID, Status: model.DocStatusPending,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := deps.Store.SaveDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.SaveChunks(ctx, []model.Chunk{
		{ID: "c1", DocumentID: "doc_1", DatasetID: d.ID, Content: "x"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.Datasets.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Store.GetDocument(ctx, "doc_1"); !errors.Is(err, model.ErrNotFound) {
		t.Error("document not cascaded")
	}
}

func TestDatasetStats(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	deps.Store.SaveDocument(ctx, &model.Document{ID: "d1", DatasetID: d.ID,
		Status: model.DocStatusCompleted, FileSize: 42, CreatedAt: time.Now(), UpdatedAt: time.Now()})

	stats, err := svc.Datasets.Stats(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalDocuments != 1 || stats.CompletedDocs != 1 || stats.TotalFileSize != 42 {
		t.Errorf("stats: %+v", stats)
	}
}

// ---------------------------------------------------------------------------
// documents
// ---------------------------------------------------------------------------

func TestDocumentUploadValidation(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})

	if _, err := svc.Documents.Upload(ctx, &UploadRequest{DatasetID: d.ID}); err == nil {
		t.Error("missing filename should fail")
	}
	if _, err := svc.Documents.Upload(ctx, &UploadRequest{DatasetID: d.ID, FileName: "a.txt"}); err == nil {
		t.Error("empty content should fail")
	}
	if _, err := svc.Documents.Upload(ctx, &UploadRequest{DatasetID: "missing", FileName: "a.txt", Content: []byte("x")}); err == nil {
		t.Error("missing dataset should fail")
	}
}

func TestDocumentUploadAndReplace(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})

	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "notes.txt", Content: []byte("v1 content"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != model.DocStatusPending || resp.Size != int64(len("v1 content")) {
		t.Errorf("upload resp: %+v", resp)
	}
	docID := resp.DocumentID

	// the raw file must be reachable through the object store
	doc, err := deps.Store.GetDocument(ctx, docID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := deps.Objects.Get(doc.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "v1 content" {
		t.Errorf("object content: %q", raw)
	}

	// replacing the document keeps the ID and updates content
	resp2, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, DocumentID: docID, FileName: "notes.txt", Content: []byte("v2 content"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp2.DocumentID != docID {
		t.Errorf("replace changed document id: %s -> %s", docID, resp2.DocumentID)
	}
	doc, _ = deps.Store.GetDocument(ctx, docID)
	if doc.FileSize != int64(len("v2 content")) {
		t.Errorf("size after replace: %d", doc.FileSize)
	}
	raw, _ = deps.Objects.Get(doc.FilePath)
	if string(raw) != "v2 content" {
		t.Errorf("object after replace: %q", raw)
	}
}

func TestDocumentDeleteRemovesObjectAndChunks(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("bye"),
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := deps.Store.GetDocument(ctx, resp.DocumentID)
	deps.Store.SaveChunks(ctx, []model.Chunk{
		{ID: "c1", DocumentID: doc.ID, DatasetID: d.ID, Content: "x"},
	})

	if err := svc.Documents.Delete(ctx, d.ID, doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Store.GetDocument(ctx, doc.ID); !errors.Is(err, model.ErrNotFound) {
		t.Error("document still present")
	}
	chunks, _ := deps.Store.ListChunks(ctx, []string{"c1"})
	if len(chunks) != 0 {
		t.Error("chunks not deleted")
	}
	if _, err := deps.Objects.Get(doc.FilePath); err == nil {
		t.Error("object file not deleted")
	}
}

func TestDocumentUpdateSyncsVectorPayload(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("x"),
		Tags: []string{"old"}, Metadata: map[string]any{"source": "db"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// simulate an ingested vector with the original denormalized fields
	if err := deps.Vectors.Upsert(ctx, []vector.Point{{
		ID: "chk1", DatasetID: d.ID, DocumentID: resp.DocumentID, ChunkID: "chk1",
		Tags: []string{"old"}, Metadata: map[string]string{"source": "db"},
	}}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Documents.Update(ctx, d.ID, resp.DocumentID, &UpdateDocRequest{
		Tags: []string{"new"}, Metadata: map[string]any{"source": "web"},
	}); err != nil {
		t.Fatal(err)
	}
	p, ok := deps.Vectors.(*fakeVectors).points[d.ID+"/chk1"]
	if !ok {
		t.Fatal("vector point missing")
	}
	if len(p.Tags) != 1 || p.Tags[0] != "new" {
		t.Errorf("payload tags not synced: %v", p.Tags)
	}
	if p.Metadata["source"] != "web" {
		t.Errorf("payload metadata not synced: %v", p.Metadata)
	}

	// removing a field must also remove it from the payload
	if _, err := svc.Documents.Update(ctx, d.ID, resp.DocumentID, &UpdateDocRequest{
		Tags: []string{}, Metadata: map[string]any{},
	}); err != nil {
		t.Fatal(err)
	}
	p = deps.Vectors.(*fakeVectors).points[d.ID+"/chk1"]
	if len(p.Tags) != 0 || len(p.Metadata) != 0 {
		t.Errorf("removed fields not cleared: tags=%v meta=%v", p.Tags, p.Metadata)
	}
}

func TestDocumentUpdateRejectedWhileProcessing(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("x"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// simulate an in-flight ingest
	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusProcessing
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Documents.Update(ctx, d.ID, resp.DocumentID, &UpdateDocRequest{Tags: []string{"x"}})
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 409 {
		t.Errorf("expected 409 conflict, got: %v", err)
	}

	// once the job finishes, the update goes through
	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusCompleted
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Documents.Update(ctx, d.ID, resp.DocumentID, &UpdateDocRequest{Tags: []string{"x"}}); err != nil {
		t.Errorf("update after completion: %v", err)
	}
}

func TestDocumentReplaceRejectedWhileProcessing(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("v1"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusProcessing
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, DocumentID: resp.DocumentID, FileName: "a.txt", Content: []byte("v2"),
	})
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 409 {
		t.Errorf("expected 409 conflict, got: %v", err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusCompleted
	}); err != nil {
		t.Fatal(err)
	}
	replaced, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, DocumentID: resp.DocumentID, FileName: "a.txt", Content: []byte("v2"),
	})
	if err != nil {
		t.Fatalf("replace after completion: %v", err)
	}
	if replaced.DocumentID != resp.DocumentID {
		t.Errorf("replace changed id: %s", replaced.DocumentID)
	}
}

func TestDocumentReindexRejectedWhileProcessing(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("x"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusProcessing
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Documents.Reindex(ctx, d.ID, resp.DocumentID)
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 409 {
		t.Errorf("expected 409 conflict, got: %v", err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusCompleted
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Documents.Reindex(ctx, d.ID, resp.DocumentID); err != nil {
		t.Errorf("reindex after completion: %v", err)
	}
}

func TestDocumentDeleteRejectedWhileProcessing(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	resp, err := svc.Documents.Upload(ctx, &UploadRequest{
		DatasetID: d.ID, FileName: "a.txt", Content: []byte("x"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusProcessing
	}); err != nil {
		t.Fatal(err)
	}
	err = svc.Documents.Delete(ctx, d.ID, resp.DocumentID)
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 409 {
		t.Errorf("expected 409 conflict, got: %v", err)
	}

	// no partial state must have been created
	if _, err := deps.Store.GetDocument(ctx, resp.DocumentID); err != nil {
		t.Errorf("document missing after rejected delete: %v", err)
	}

	if err := deps.Store.UpdateDocument(ctx, resp.DocumentID, func(dd *model.Document) {
		dd.Status = model.DocStatusCompleted
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Documents.Delete(ctx, d.ID, resp.DocumentID); err != nil {
		t.Errorf("delete after completion: %v", err)
	}
}

func TestDocumentListFiltering(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	for i := 0; i < 3; i++ {
		if _, err := svc.Documents.Upload(ctx, &UploadRequest{
			DatasetID: d.ID, FileName: "f.txt", Content: []byte("x"),
		}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := svc.Documents.List(ctx, &ListQuery{DatasetID: d.ID, Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 3 || len(res.Documents) != 2 {
		t.Errorf("list: total=%d len=%d", res.Total, len(res.Documents))
	}
}

func TestModelSingleDefaultPerType(t *testing.T) {
	svc := New(newDeps(t))
	ctx := context.Background()

	a, err := svc.Models.Create(ctx, &CreateRequest{
		Name: "a", ModelType: model.ModelTypeChat, Provider: "openai", ModelName: "m1", IsDefault: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Models.Create(ctx, &CreateRequest{
		Name: "b", ModelType: model.ModelTypeChat, Provider: "openai", ModelName: "m2", IsDefault: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// b is now the default; a must have been demoted
	gotB, _ := svc.Models.Get(ctx, b.ID)
	gotA, _ := svc.Models.Get(ctx, a.ID)
	if !gotB.IsDefault {
		t.Error("new default not set")
	}
	if gotA.IsDefault {
		t.Error("old default was not demoted")
	}

	// setting the default via Update also demotes the others
	if _, err := svc.Models.Update(ctx, a.ID, &UpdateRequest{IsDefault: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	gotA, _ = svc.Models.Get(ctx, a.ID)
	gotB, _ = svc.Models.Get(ctx, b.ID)
	if !gotA.IsDefault || gotB.IsDefault {
		t.Errorf("update default swap failed: a=%v b=%v", gotA.IsDefault, gotB.IsDefault)
	}
}

func TestBatchDeletePartialFailure(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		resp, err := svc.Documents.Upload(ctx, &UploadRequest{
			DatasetID: d.ID, FileName: "f.txt", Content: []byte("x"),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, resp.DocumentID)
	}
	// one document is mid-ingest -> delete must be rejected for it
	if err := deps.Store.UpdateDocument(ctx, ids[1], func(dd *model.Document) {
		dd.Status = model.DocStatusProcessing
	}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Documents.BatchDelete(ctx, d.ID, append(ids, "missing_doc"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 3 { // two deletes + already-gone id counts as deleted
		t.Errorf("deleted = %d, want 3", res.Deleted)
	}
	if len(res.Failed) != 1 || res.Failed[0].DocumentID != ids[1] || res.Failed[0].Code != 409 {
		t.Errorf("failed = %+v", res.Failed)
	}
	// the other documents are really gone
	for _, id := range []string{ids[0], ids[2]} {
		if _, err := deps.Store.GetDocument(ctx, id); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("doc %s still present", id)
		}
	}
}

func TestDatasetDeleteFailsFastOnVectorError(t *testing.T) {
	deps := newDeps(t)
	svc := New(deps)
	ctx := context.Background()

	d, _ := svc.Datasets.Create(ctx, &CreateDatasetRequest{Name: "ds"})
	broken := &failingVectors{VectorStore: deps.Vectors}
	deps.Vectors = broken
	svc = New(deps)

	err := svc.Datasets.Delete(ctx, d.ID)
	appErr, ok := model.AsAppError(err)
	if !ok || appErr.Code != 500 {
		t.Fatalf("expected 500, got %v", err)
	}
	// dataset must survive so the client can retry
	if _, err := svc.Datasets.Get(ctx, d.ID); err != nil {
		t.Errorf("dataset was deleted despite vector failure: %v", err)
	}
}

// failingVectors fails every vector operation.
type failingVectors struct{ vector.VectorStore }

func (f *failingVectors) DeleteByDataset(context.Context, string) error {
	return fmt.Errorf("qdrant down")
}

func TestNormalizeRetrievalMode(t *testing.T) {
	cases := map[string]string{
		"standard": modeStandard,
		"deep":     modeDeep,
		// unknown / empty fall back to standard
		"":       modeStandard,
		"smart":  modeStandard,
		"hybrid": modeStandard,
	}
	for in, want := range cases {
		if got := normalizeRetrievalMode(in); got != want {
			t.Errorf("normalizeRetrievalMode(%q) = %q, want %q", in, got, want)
		}
	}
}
