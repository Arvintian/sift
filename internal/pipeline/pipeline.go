// Package pipeline runs the asynchronous document ingest pipeline.
//
// Jobs are persisted in the store's job queue so multiple sift instances
// can share one queue: workers lease jobs atomically, and stale leases
// from crashed instances are recovered by other instances.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// Pipeline accepts ingest jobs and processes them with a worker pool
// backed by the persistent job queue.
type Pipeline struct {
	store      store.Store
	objects    object.ObjectStore
	vectors    vector.VectorStore
	factory    *llm.FactoryImpl
	logger     *slog.Logger
	batchSz    int
	numWorkers int
	maxPending int
	workerID   string
	pollPeriod time.Duration
	lease      time.Duration
	wg         sync.WaitGroup
	cancelFn   context.CancelFunc
}

// Options configure the pipeline.
type Options struct {
	// QueueSize is the maximum number of pending jobs (backpressure).
	QueueSize int
	// NumWorkers is the worker pool size of this instance.
	NumWorkers int
	// BatchSize is the embedding batch size.
	BatchSize int
	// PollPeriod is how long workers wait when the queue is empty
	// (default 3s).
	PollPeriod time.Duration
	// Lease is how long a claimed job stays reserved before other
	// instances may recover it (default 10m).
	Lease time.Duration
}

// New builds a pipeline. Call Start to launch workers.
func New(st store.Store, obj object.ObjectStore, vs vector.VectorStore, f *llm.FactoryImpl, opts Options, logger *slog.Logger) *Pipeline {
	if opts.QueueSize <= 0 {
		opts.QueueSize = 1000
	}
	if opts.NumWorkers <= 0 {
		opts.NumWorkers = 4
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 10
	}
	if opts.PollPeriod <= 0 {
		opts.PollPeriod = 3 * time.Second
	}
	if opts.Lease <= 0 {
		opts.Lease = 10 * time.Minute
	}
	return &Pipeline{
		store:      st,
		objects:    obj,
		vectors:    vs,
		factory:    f,
		logger:     logger,
		batchSz:    opts.BatchSize,
		numWorkers: opts.NumWorkers,
		maxPending: opts.QueueSize,
		workerID:   model.NewID("wkr"),
		pollPeriod: opts.PollPeriod,
		lease:      opts.Lease,
	}
}

// Start launches the worker pool.
func (p *Pipeline) Start(ctx context.Context) {
	ctx, p.cancelFn = context.WithCancel(ctx)
	for i := 0; i < p.numWorkers; i++ {
		p.wg.Add(1)
		go p.worker(ctx)
	}
}

// Submit enqueues a document for ingest. Returns an error when the pending
// queue is at capacity so callers can surface backpressure. The capacity
// check and the insert happen atomically in one transaction, so concurrent
// submitters cannot jointly overshoot the queue limit.
func (p *Pipeline) Submit(ctx context.Context, documentID string) error {
	job := &model.Job{
		ID:          model.NewID("job"),
		Type:        model.JobTypeIngest,
		Payload:     documentID,
		MaxAttempts: 3,
	}
	if err := p.store.EnqueueJobIfBelow(ctx, p.maxPending, job); err != nil {
		if errors.Is(err, store.ErrQueueFull) {
			return fmt.Errorf("pipeline queue is full (%d pending)", p.maxPending)
		}
		return err
	}
	return nil
}

// Stop shuts down workers; in-flight jobs keep their lease and are
// recovered by any instance once it expires.
func (p *Pipeline) Stop() {
	if p.cancelFn != nil {
		p.cancelFn()
	}
	p.wg.Wait()
}

func (p *Pipeline) worker(ctx context.Context) {
	defer p.wg.Done()
	for {
		if ctx.Err() != nil {
			return
		}
		job, err := p.store.LeaseJob(ctx, p.workerID, p.lease)
		if errors.Is(err, store.ErrEmptyQueue) {
			// Requeue leases left behind by crashed instances, then idle.
			if ctx.Err() == nil {
				_ = p.store.RecoverStaleJobs(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(p.pollPeriod):
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.logger.Error("pipeline: lease job failed", "worker", p.workerID, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(p.pollPeriod):
			}
			continue
		}

		p.logger.Info("pipeline: job leased", "job_id", job.ID, "doc_id", job.Payload,
			"worker", p.workerID, "attempt", job.Attempts)

		err = p.process(ctx, job.Payload)
		if err == nil {
			if cerr := p.store.CompleteJob(context.WithoutCancel(ctx), job.ID); cerr != nil {
				p.logger.Error("pipeline: complete job failed", "job_id", job.ID, "err", cerr)
			}
			continue
		}

		failed, ferr := p.store.FailJob(context.WithoutCancel(ctx), job.ID, err.Error())
		if ferr != nil {
			p.logger.Error("pipeline: fail job bookkeeping failed", "job_id", job.ID, "err", ferr)
			continue
		}
		if failed.Status == model.JobStatusFailed {
			// Exhausted all attempts: mark the document failed.
			p.setStatus(job.Payload, model.DocStatusFailed, err.Error())
			p.logger.Error("pipeline: document failed permanently",
				"doc_id", job.Payload, "attempts", failed.Attempts, "err", err)
		} else {
			p.setStatus(job.Payload, model.DocStatusProcessing,
				fmt.Sprintf("failed (attempt %d/%d), retrying: %v",
					failed.Attempts, failed.MaxAttempts, err))
		}
	}
}

func (p *Pipeline) process(ctx context.Context, docID string) error {
	doc, err := p.store.GetDocument(ctx, docID)
	if err != nil {
		// Document was deleted while queued: drop the job.
		p.logger.Warn("pipeline: document gone, skipping job", "doc_id", docID, "err", err)
		return nil
	}
	p.setStatus(docID, model.DocStatusProcessing, "processing")

	ds, err := p.store.GetDataset(ctx, doc.DatasetID)
	if err != nil {
		return fmt.Errorf("dataset not found: %w", err)
	}

	// Fetch and extract text
	raw, err := p.objects.Get(doc.FilePath)
	if err != nil {
		return fmt.Errorf("read object: %w", err)
	}
	text, err := ExtractText(doc.Filename, raw)
	if err != nil {
		return err
	}

	// Chunk
	chunker := NewChunker(ds.Config.ChunkSize, ds.Config.ChunkOverlap)
	chunks := chunker.Chunk(text)
	if len(chunks) == 0 {
		return fmt.Errorf("chunking produced no content")
	}

	// Embed + index
	if err := p.indexChunks(ctx, ds, doc, chunks); err != nil {
		return err
	}

	p.setStatus(docID, model.DocStatusCompleted, fmt.Sprintf("indexed %d chunks", len(chunks)))
	p.logger.Info("pipeline: document indexed", "doc_id", docID, "chunks", len(chunks))
	return nil
}

func (p *Pipeline) indexChunks(ctx context.Context, ds *model.Dataset, doc *model.Document, chunks []Chunk) error {
	embedder, err := p.resolveEmbedder(ds)
	if err != nil {
		return err
	}

	// Denormalize document tags/metadata into the vector payload so
	// search filters run in the vector backend.
	meta := make(map[string]string, len(doc.Metadata))
	for k, v := range doc.Metadata {
		meta[k] = fmt.Sprint(v)
	}

	// Replace stale index
	_ = p.vectors.DeleteByDocument(ctx, ds.ID, doc.ID)
	_ = p.store.DeleteChunksByDocument(ctx, doc.ID)

	for start := 0; start < len(chunks); start += p.batchSz {
		end := start + p.batchSz
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[start:end]
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Content
		}

		vecs, err := embedder.Embed(ctx, texts)
		if err != nil {
			return fmt.Errorf("embed batch: %w", err)
		}

		// The document may have been deleted while this batch was being
		// embedded; stop committing and tear down whatever earlier batches
		// already wrote so no orphaned chunks/vectors are left behind.
		if _, err := p.store.GetDocument(ctx, doc.ID); err != nil {
			p.removeIndex(ctx, ds.ID, doc.ID)
			p.logger.Warn("pipeline: document deleted mid-ingest, partial index cleaned up", "doc_id", doc.ID)
			return nil
		}

		var points []vector.Point
		var newChunks []model.Chunk
		for i, c := range batch {
			chunkID := model.NewID("chk")
			newChunks = append(newChunks, model.Chunk{
				ID:           chunkID,
				DocumentID:   doc.ID,
				DatasetID:    ds.ID,
				SectionTitle: c.SectionTitle,
				Content:      c.Content,
				Seq:          start + i,
			})
			points = append(points, vector.Point{
				ID:         chunkID,
				DatasetID:  ds.ID,
				DocumentID: doc.ID,
				ChunkID:    chunkID,
				Vectors:    vecs[i],
				Tags:       doc.Tags,
				Metadata:   meta,
			})
		}
		if err := p.store.SaveChunks(ctx, newChunks); err != nil {
			return err
		}
		if err := p.vectors.Upsert(ctx, points); err != nil {
			return err
		}
		p.setStatus(doc.ID, model.DocStatusProcessing,
			fmt.Sprintf("embedded %d/%d chunks", end, len(chunks)))
	}
	// Cover deletion that slipped in after the final batch commit.
	if _, err := p.store.GetDocument(ctx, doc.ID); err != nil {
		p.removeIndex(ctx, ds.ID, doc.ID)
		p.logger.Warn("pipeline: document deleted mid-ingest, partial index cleaned up", "doc_id", doc.ID)
		return nil
	}
	return nil
}

// removeIndex tears down a document's vectors and chunk rows; used when a
// deleted document's partially built index must be cleaned up.
func (p *Pipeline) removeIndex(ctx context.Context, datasetID, docID string) {
	_ = p.vectors.DeleteByDocument(ctx, datasetID, docID)
	_ = p.store.DeleteChunksByDocument(ctx, docID)
}

// resolveEmbedder picks the dataset dense model, then falls back to the
// default embedding model (matching the search path). Fails when neither
// is configured.
func (p *Pipeline) resolveEmbedder(ds *model.Dataset) (llm.Embedder, error) {
	if ds.DenseModelID != "" {
		if e, err := p.factory.Embedder(ds.DenseModelID); err == nil {
			return e, nil
		} else {
			p.logger.Warn("pipeline: dense model unavailable, falling back to default",
				"dataset_id", ds.ID, "model_id", ds.DenseModelID, "err", err)
		}
	}
	if def, err := p.store.FindDefaultModel(context.Background(), model.ModelTypeEmbedding); err == nil {
		if e, err := p.factory.Embedder(def.ID); err == nil {
			return e, nil
		}
	}
	return nil, fmt.Errorf("no embedding model configured for dataset %s (set a dense model or mark a default embedding model)", ds.ID)
}

func (p *Pipeline) setStatus(docID, status, msg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.store.UpdateDocument(ctx, docID, func(d *model.Document) {
		d.Status = status
		d.ProgressMsg = msg
	})
}

// ExtractText converts raw file bytes into Markdown text. Only Markdown
// files (.md / .markdown) are supported; everything else is rejected.
//
// Structural validation (does the content parse into blocks?) is left to
// the chunker, which parses the document exactly once; ExtractText only
// rejects empty content here.
func ExtractText(filename string, data []byte) (string, error) {
	lower := strings.ToLower(filename)
	if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") {
		return "", fmt.Errorf("unsupported document type %q: only markdown (.md/.markdown) is supported", filename)
	}

	text := stripBOM(data)
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("markdown in %q is empty", filename)
	}
	return text, nil
}

func stripBOM(data []byte) string {
	return strings.TrimPrefix(string(data), "\ufeff")
}
