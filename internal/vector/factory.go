package vector

import (
	"fmt"
	"time"
)

// Supported vector database drivers.
const (
	DriverQdrant = "qdrant"
	// Future drivers plug in here, e.g.:
	// DriverMilvus    = "milvus"
	// DriverPgvector  = "pgvector"
)

// Options selects and configures a vector backend. Backend-specific fields
// are passed through to the corresponding implementation.
type Options struct {
	// Driver selects the backend (default "qdrant").
	Driver string
	// Endpoint is the backend address, host:port (default per backend).
	Endpoint string
	// APIKey authenticates against the backend (optional).
	APIKey string
	// Collection is the target collection/index (default "sift_chunks").
	Collection string
	// Dimension is the vector size used when creating the collection.
	Dimension int
	// Timeout bounds connection bootstrap (default per backend).
	Timeout time.Duration
	// PoolSize is the backend connection pool size (default per backend).
	PoolSize int
}

// New builds a VectorStore for the configured driver.
func New(opts Options) (VectorStore, error) {
	switch opts.Driver {
	case "", DriverQdrant:
		return NewQdrantStore(QdrantOptions{
			Endpoint:   opts.Endpoint,
			APIKey:     opts.APIKey,
			Collection: opts.Collection,
			Dimension:  opts.Dimension,
			Timeout:    opts.Timeout,
			PoolSize:   opts.PoolSize,
		})
	default:
		return nil, fmt.Errorf("vector: unsupported driver %q (supported: %s)",
			opts.Driver, DriverQdrant)
	}
}
