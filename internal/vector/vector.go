package vector

import "context"

// Point is a single indexed vector with its ownership metadata.
type Point struct {
	ID         string    `json:"id"`
	DatasetID  string    `json:"dataset_id"`
	DocumentID string    `json:"document_id"`
	ChunkID    string    `json:"chunk_id"`
	Vectors    []float32 `json:"vectors"`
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
	// Search returns the topK most similar points within a dataset.
	Search(ctx context.Context, datasetID string, query []float32, topK int) ([]Hit, error)
	// Close releases backend resources.
	Close() error
}
