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
	"testing"
	"time"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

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
	if _, err := objs.Put("datasets/ds1/"+docID+"/a.txt", bytes.NewReader(text)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDocument(context.Background(), &model.Document{
		ID: docID, DatasetID: "ds1", Title: "a", Filename: "a.txt",
		FilePath: "datasets/ds1/" + docID + "/a.txt",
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
