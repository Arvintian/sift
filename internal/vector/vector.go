package vector

import "context"

// Point is a single indexed vector with its ownership metadata.
type Point struct {
	ID         string    `json:"id"`
	DatasetID  string    `json:"dataset_id"`
	DocumentID string    `json:"document_id"`
	ChunkID    string    `json:"chunk_id"`
	Vectors    []float32 `json:"vectors"`
	// Tags and Metadata are denormalized document fields stored in the
	// vector payload so searches can filter on them in the backend.
	// Metadata values are stringified for exact-match filtering.
	Tags     []string          `json:"tags,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// SearchOptions narrows Search results inside the vector backend.
type SearchOptions struct {
	// Tags keeps points whose tag field matches any of these values.
	Tags []string
	// Metadata keeps points whose stored metadata matches every key/value pair.
	Metadata map[string]string
	// ScoreThreshold keeps points with score >= this value (0 disables it).
	ScoreThreshold float64
}

// Hit is a search result produced by the vector index.
type Hit struct {
	ChunkID string
	Score   float64
}

// VectorStore is the vector backend interface. Implementations wrap a
// concrete vector database (Qdrant today; Milvus, pgvector, Elasticsearch
// etc. can be added behind the same contract via a new Options.Driver).
type VectorStore interface {
	// Upsert inserts or replaces chunk vectors with ownership metadata.
	Upsert(ctx context.Context, points []Point) error
	// DeleteByDocument removes all vectors belonging to a document.
	DeleteByDocument(ctx context.Context, datasetID, documentID string) error
	// DeleteByDataset removes all vectors belonging to a dataset.
	DeleteByDataset(ctx context.Context, datasetID string) error
	// UpdatePayload updates the denormalized tags/metadata of every vector
	// belonging to a document so tag/metadata filters stay in sync after
	// the document record is patched (no re-embedding required).
	// Removed fields are deleted from the payload.
	UpdatePayload(ctx context.Context, datasetID, documentID string, tags []string, metadata map[string]string) error
	// Search returns the topK most similar points within a dataset,
	// filtered by the given options.
	Search(ctx context.Context, datasetID string, query []float32, topK int, opts SearchOptions) ([]Hit, error)
	// Close releases backend resources.
	Close() error
}
