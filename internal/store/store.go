// Package store defines the metadata repository contract and SQL-backed
// implementations (SQLite via GORM, MySQL via GORM).
package store

import (
	"context"
	"errors"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

// ModelFilter narrows model listing.
type ModelFilter struct {
	ModelType string
	Provider  string
	Status    string
}

// DocumentFilter narrows document listing.
type DocumentFilter struct {
	DatasetID   string
	DocumentIDs []string
	Page        int // 1-based; 0 means no pagination
	PageSize    int
}

// DocumentPage is a page of documents plus the total count.
type DocumentPage struct {
	Documents []model.Document
	Total     int64
}

// Store is the metadata repository interface implemented by backends.
type Store interface {
	// Models
	SaveModel(ctx context.Context, m *model.AIModel) error
	UpdateModel(ctx context.Context, id string, fn func(*model.AIModel)) error
	GetModel(ctx context.Context, id string) (*model.AIModel, error)
	ListModels(ctx context.Context, f ModelFilter) ([]model.AIModel, error)
	DeleteModel(ctx context.Context, id string) error
	FindDefaultModel(ctx context.Context, modelType string) (*model.AIModel, error)
	FindModelByEndpoint(ctx context.Context, provider, modelName, apiBase string) (*model.AIModel, error)

	// Datasets
	SaveDataset(ctx context.Context, d *model.Dataset) error
	UpdateDataset(ctx context.Context, id string, fn func(*model.Dataset)) error
	GetDataset(ctx context.Context, id string) (*model.Dataset, error)
	ListDatasets(ctx context.Context, status string) ([]model.Dataset, error)
	DeleteDataset(ctx context.Context, id string) error

	// Documents
	SaveDocument(ctx context.Context, doc *model.Document) error
	UpdateDocument(ctx context.Context, id string, fn func(*model.Document)) error
	GetDocument(ctx context.Context, id string) (*model.Document, error)
	ListDocuments(ctx context.Context, f DocumentFilter) (*DocumentPage, error)
	DeleteDocument(ctx context.Context, id string) error
	CountDocumentsByStatus(ctx context.Context, datasetID string) map[string]int64
	SumDocumentSize(ctx context.Context, datasetID string) (int64, error)

	// Chunks
	SaveChunks(ctx context.Context, chunks []model.Chunk) error
	ListChunks(ctx context.Context, ids []string) ([]model.Chunk, error)
	ListChunksByDocument(ctx context.Context, datasetID, documentID string) ([]model.Chunk, error)
	DeleteChunksByDocument(ctx context.Context, documentID string) error
	DeleteChunksByDataset(ctx context.Context, datasetID string) error

	// Jobs (persistent queue shared across instances)
	EnqueueJob(ctx context.Context, job *model.Job) error
	// EnqueueJobIfBelow atomically counts pending jobs and inserts job
	// only when the count is below max; it returns ErrQueueFull otherwise.
	// The count-and-insert happens in one transaction so concurrent
	// producers cannot jointly overshoot the capacity.
	EnqueueJobIfBelow(ctx context.Context, max int, job *model.Job) error
	// LeaseJob atomically claims the oldest pending job for workerID. It
	// returns ErrEmptyQueue when no job is available (including when the
	// claim is lost to another instance).
	LeaseJob(ctx context.Context, workerID string, lease time.Duration) (*model.Job, error)
	// CompleteJob marks a job done.
	CompleteJob(ctx context.Context, id string) error
	// FailJob records a failure: the job is requeued with a backoff while
	// attempts remain, otherwise it becomes permanently failed.
	FailJob(ctx context.Context, id string, msg string) (*model.Job, error)
	// RecoverStaleJobs requeues jobs whose lease expired (crashed workers).
	RecoverStaleJobs(ctx context.Context) error
	CountPendingJobs(ctx context.Context) (int64, error)

	// Lifecycle
	Close() error
}

// ErrEmptyQueue is returned by LeaseJob when no job can be claimed.
var ErrEmptyQueue = errors.New("queue is empty")

// ErrQueueFull is returned by EnqueueJobIfBelow when the pending queue is
// already at the given capacity.
var ErrQueueFull = errors.New("queue is full")
