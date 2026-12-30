package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

func newTestStore(t *testing.T) *GormStore {
	t.Helper()
	s, err := NewGormStore(GormOptions{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// ---------------------------------------------------------------------------
// models
// ---------------------------------------------------------------------------

func TestModelCRUD(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	m := &model.AIModel{
		ID: "mdl_1", Name: "gpt", ModelType: model.ModelTypeChat,
		Provider: "openai", ModelName: "gpt-4o",
		Config: model.AIModelConfig{APIKey: "k", APIBase: "https://api.example.com"},
		Status: "active", IsActive: true,
		CreatedAt: now(), UpdatedAt: now(),
	}
	if err := s.SaveModel(ctx, m); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetModel(ctx, "mdl_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Config.APIKey != "k" || got.ModelName != "gpt-4o" {
		t.Errorf("roundtrip lost fields: %+v", got)
	}

	if err := s.UpdateModel(ctx, "mdl_1", func(m *model.AIModel) {
		m.Name = "renamed"
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetModel(ctx, "mdl_1")
	if got.Name != "renamed" || got.ModelName != "gpt-4o" {
		t.Errorf("update lost fields: %+v", got)
	}

	list, err := s.ListModels(ctx, ModelFilter{ModelType: model.ModelTypeChat})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("ListModels = %d, want 1", len(list))
	}
	list, _ = s.ListModels(ctx, ModelFilter{ModelType: model.ModelTypeEmbedding})
	if len(list) != 0 {
		t.Errorf("filter failed: %d", len(list))
	}

	if err := s.DeleteModel(ctx, "mdl_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetModel(ctx, "mdl_1"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetModel after delete: %v", err)
	}
	if err := s.DeleteModel(ctx, "mdl_1"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("double delete: %v", err)
	}
}

func TestModelDefaultExclusivity(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, id := range []string{"m1", "m2"} {
		m := &model.AIModel{
			ID: id, ModelType: model.ModelTypeEmbedding, IsActive: true,
			IsDefault: true, Status: "active", CreatedAt: now(), UpdatedAt: now(),
		}
		if err := s.SaveModel(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	// only the newest default remains
	first, err := s.FindDefaultModel(ctx, model.ModelTypeEmbedding)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "m2" {
		t.Errorf("default = %s, want m2", first.ID)
	}
	m1, _ := s.GetModel(ctx, "m1")
	if m1.IsDefault {
		t.Error("m1 should have lost default flag")
	}
}

func TestFindModelByEndpoint(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	m := &model.AIModel{
		ID: "mdl_1", ModelType: model.ModelTypeEmbedding, Provider: "openai",
		ModelName: "emb-1", Status: "active",
		Config:    model.AIModelConfig{APIBase: "https://a.example.com"},
		CreatedAt: now(), UpdatedAt: now(),
	}
	if err := s.SaveModel(ctx, m); err != nil {
		t.Fatal(err)
	}

	got, err := s.FindModelByEndpoint(ctx, "openai", "emb-1", "https://a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "mdl_1" {
		t.Errorf("got %s", got.ID)
	}
	if _, err := s.FindModelByEndpoint(ctx, "openai", "emb-1", "https://other"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("wrong api_base: %v", err)
	}
}

// ---------------------------------------------------------------------------
// datasets / documents / chunks
// ---------------------------------------------------------------------------

func TestDatasetDocumentChunkLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	ds := &model.Dataset{ID: "ds_1", Name: "d", Status: "active",
		Config: model.DatasetConfig{ChunkSize: 512}, CreatedAt: now(), UpdatedAt: now()}
	if err := s.SaveDataset(ctx, ds); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 5; i++ {
		id := model.NewID("doc")
		doc := &model.Document{
			ID: id, DatasetID: "ds_1", Title: id, Filename: "f.txt",
			FilePath: id, FileSize: int64(100 * (i + 1)),
			Status: model.DocStatusPending, CreatedAt: now(), UpdatedAt: now(),
		}
		if err := s.SaveDocument(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}

	// pagination
	page, err := s.ListDocuments(ctx, DocumentFilter{DatasetID: "ds_1", Page: 2, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 5 || len(page.Documents) != 2 {
		t.Errorf("page = total %d len %d, want 5/2", page.Total, len(page.Documents))
	}

	// status counts and size sum
	counts := s.CountDocumentsByStatus(ctx, "ds_1")
	if counts[model.DocStatusPending] != 5 {
		t.Errorf("counts: %v", counts)
	}
	size, err := s.SumDocumentSize(ctx, "ds_1")
	if err != nil {
		t.Fatal(err)
	}
	if size != 100+200+300+400+500 {
		t.Errorf("size sum = %d", size)
	}

	// chunks
	chunks := []model.Chunk{
		{ID: "c1", DocumentID: "d1", DatasetID: "ds_1", Content: "a", Seq: 0},
		{ID: "c2", DocumentID: "d1", DatasetID: "ds_1", Content: "b", Seq: 1},
	}
	if err := s.SaveChunks(ctx, chunks); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListChunks(ctx, []string{"c1", "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("ListChunks = %d", len(got))
	}
	byDoc, err := s.ListChunksByDocument(ctx, "ds_1", "d1")
	if err != nil {
		t.Fatal(err)
	}
	if len(byDoc) != 2 || byDoc[0].Seq > byDoc[1].Seq {
		t.Errorf("ordering: %+v", byDoc)
	}

	// deleting a dataset cascades documents and chunks
	if err := s.DeleteDataset(ctx, "ds_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDataset(ctx, "ds_1"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("dataset still present")
	}
	if page, err := s.ListDocuments(ctx, DocumentFilter{DatasetID: "ds_1"}); err != nil || page.Total != 0 {
		t.Errorf("documents not cascaded: %v %v", page, err)
	}
}

func TestDocumentJSONFieldsRoundtrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	doc := &model.Document{
		ID: "doc_1", DatasetID: "ds_1", Status: model.DocStatusPending,
		Metadata:  map[string]any{"author": "arvin", "pages": 3},
		Tags:      []string{"a", "b"},
		CreatedAt: now(), UpdatedAt: now(),
	}
	if err := s.SaveDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDocument(ctx, "doc_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["author"] != "arvin" {
		t.Errorf("metadata: %v", got.Metadata)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "a" {
		t.Errorf("tags: %v", got.Tags)
	}
}

// ---------------------------------------------------------------------------
// job queue
// ---------------------------------------------------------------------------

func TestJobEnqueueLeaseComplete(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	n, err := s.CountPendingJobs(ctx)
	if err != nil || n != 0 {
		t.Fatalf("empty queue: %d %v", n, err)
	}
	if _, err := s.LeaseJob(ctx, "w1", time.Minute); !errors.Is(err, ErrEmptyQueue) {
		t.Errorf("lease on empty queue: %v", err)
	}

	for i := 0; i < 3; i++ {
		job := &model.Job{ID: model.NewID("job"), Type: model.JobTypeIngest, Payload: "doc"}
		if err := s.EnqueueJob(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := s.CountPendingJobs(ctx); n != 3 {
		t.Errorf("pending = %d", n)
	}

	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		job, err := s.LeaseJob(ctx, "w1", time.Minute)
		if err != nil {
			t.Fatalf("lease %d: %v", i, err)
		}
		if seen[job.ID] {
			t.Errorf("job %s leased twice", job.ID)
		}
		seen[job.ID] = true
		if job.Status != model.JobStatusRunning || job.Attempts != 1 {
			t.Errorf("leased job: %+v", job)
		}
		if err := s.CompleteJob(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	// all done: queue drained
	if _, err := s.LeaseJob(ctx, "w1", time.Minute); !errors.Is(err, ErrEmptyQueue) {
		t.Errorf("queue not drained: %v", err)
	}
}

func TestJobLeaseIsExclusiveAcrossWorkers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	job := &model.Job{ID: "job_1", Type: model.JobTypeIngest, Payload: "doc"}
	if err := s.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	a, err := s.LeaseJob(ctx, "workerA", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// workerB must not steal a live lease
	if _, err := s.LeaseJob(ctx, "workerB", time.Minute); !errors.Is(err, ErrEmptyQueue) {
		t.Errorf("live lease was stolen: %v", err)
	}
	if a.LockedBy != "workerA" {
		t.Errorf("locked_by = %s", a.LockedBy)
	}
}

func TestJobFailRequeuesWithBackoff(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	job := &model.Job{ID: "job_1", Type: model.JobTypeIngest, Payload: "doc", MaxAttempts: 3}
	if err := s.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	leased, err := s.LeaseJob(ctx, "w", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.FailJob(ctx, leased.ID, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != model.JobStatusPending {
		t.Errorf("status = %s, want pending", failed.Status)
	}
	if failed.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", failed.Attempts)
	}
	if !failed.AvailableAt.After(time.Now()) {
		t.Errorf("backoff not applied: %v", failed.AvailableAt)
	}
	// not immediately claimable while the backoff window is open
	if _, err := s.LeaseJob(ctx, "w", time.Minute); !errors.Is(err, ErrEmptyQueue) {
		t.Errorf("job claimable during backoff: %v", err)
	}
}

func TestJobPermanentFailureAfterMaxAttempts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	job := &model.Job{ID: "job_1", Type: model.JobTypeIngest, Payload: "doc", MaxAttempts: 1}
	if err := s.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	leased, err := s.LeaseJob(ctx, "w", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.FailJob(ctx, leased.ID, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != model.JobStatusFailed {
		t.Errorf("status = %s, want failed", failed.Status)
	}
	if failed.Error != "boom" {
		t.Errorf("error = %q", failed.Error)
	}
	if n, _ := s.CountPendingJobs(ctx); n != 0 {
		t.Errorf("failed job still pending")
	}
}

func TestJobStaleLeaseRecovery(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	job := &model.Job{ID: "job_1", Type: model.JobTypeIngest, Payload: "doc"}
	if err := s.EnqueueJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	// lease with an already-expired lease simulates a crashed worker
	if _, err := s.LeaseJob(ctx, "dead", -time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverStaleJobs(ctx); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.LeaseJob(ctx, "alive", time.Minute)
	if err != nil {
		t.Fatalf("stale job not recovered: %v", err)
	}
	if recovered.LockedBy != "alive" {
		t.Errorf("locked_by = %s", recovered.LockedBy)
	}
}

var _ Store = (*GormStore)(nil)

func TestEnqueueJobIfBelowCapacity(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// fill to capacity
	for i := 0; i < 2; i++ {
		job := &model.Job{ID: model.NewID("job"), Type: model.JobTypeIngest, Payload: "doc"}
		if err := s.EnqueueJobIfBelow(ctx, 2, job); err != nil {
			t.Fatal(err)
		}
	}
	// at capacity: rejected, and nothing was inserted
	if err := s.EnqueueJobIfBelow(ctx, 2, &model.Job{ID: "job_x", Type: model.JobTypeIngest, Payload: "doc"}); !errors.Is(err, ErrQueueFull) {
		t.Errorf("expected ErrQueueFull, got %v", err)
	}
	if n, _ := s.CountPendingJobs(ctx); n != 2 {
		t.Errorf("rejected job was inserted: pending = %d", n)
	}

	// leasing one frees a slot
	if _, err := s.LeaseJob(ctx, "w1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueJobIfBelow(ctx, 2, &model.Job{ID: "job_y", Type: model.JobTypeIngest, Payload: "doc"}); err != nil {
		t.Errorf("enqueue after lease: %v", err)
	}
}
