package vector

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/qdrant/go-client/qdrant"
)

// QdrantOptions configures the Qdrant vector backend.
type QdrantOptions struct {
	// Endpoint is the Qdrant gRPC address, host:port (default 127.0.0.1:6334).
	Endpoint string
	// APIKey authenticates against Qdrant (optional).
	APIKey string
	// Collection is the target collection (default "sift_chunks").
	// It is created with cosine distance if missing.
	Collection string
	// Dimension is the vector size of new collections.
	Dimension int
	// Timeout bounds connection and collection bootstrap (default 30s).
	Timeout time.Duration
	// PoolSize is the gRPC connection pool size (default 1; raise it for
	// high-concurrency search workloads).
	PoolSize int
}

// QdrantStore is a VectorStore backed by Qdrant.
type QdrantStore struct {
	client     *qdrant.Client
	collection string
	dimension  int // dense vector size reported by the server for the collection
}

// NewQdrantStore connects to Qdrant and ensures the collection exists.
func NewQdrantStore(opts QdrantOptions) (*QdrantStore, error) {
	if opts.Endpoint == "" {
		opts.Endpoint = "127.0.0.1:6334"
	}
	if opts.Collection == "" {
		opts.Collection = "sift_chunks"
	}
	if opts.Dimension <= 0 {
		opts.Dimension = 256
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.PoolSize <= 0 {
		opts.PoolSize = 1
	}

	host, portStr, err := net.SplitHostPort(opts.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("qdrant: invalid endpoint %q: %w", opts.Endpoint, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("qdrant: invalid port in %q: %w", opts.Endpoint, err)
	}

	client, err := qdrant.NewClient(&qdrant.Config{
		Host:     host,
		Port:     port,
		APIKey:   opts.APIKey,
		PoolSize: uint(opts.PoolSize),
	})
	if err != nil {
		return nil, fmt.Errorf("qdrant: new client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	// Qdrant may still be booting when sift starts (common in compose
	// setups); retry the collection bootstrap with backoff.
	if err := bootstrapCollection(ctx, client, opts); err != nil {
		client.Close()
		return nil, err
	}
	dim, err := collectionDimension(ctx, client, opts.Collection)
	if err != nil {
		client.Close()
		return nil, err
	}
	return &QdrantStore{client: client, collection: opts.Collection, dimension: dim}, nil
}

// collectionDimension reads the actual dense vector size of the collection
// from the server, so pre-flight checks compare against reality rather than
// the local config (which may drift from an existing collection).
func collectionDimension(ctx context.Context, client *qdrant.Client, collection string) (int, error) {
	info, err := client.GetCollectionInfo(ctx, collection)
	if err != nil {
		return 0, fmt.Errorf("qdrant: get collection info: %w", err)
	}
	vc := info.GetConfig().GetParams().GetVectorsConfig()
	if p := vc.GetParams(); p != nil {
		return int(p.GetSize()), nil
	}
	for _, p := range vc.GetParamsMap().GetMap() {
		return int(p.GetSize()), nil // sift uses a single dense vector
	}
	return 0, nil
}

// bootstrapCollection ensures the target collection exists with a
// dataset_id keyword index, retrying transient failures with exponential
// backoff until ctx expires.
func bootstrapCollection(ctx context.Context, client *qdrant.Client, opts QdrantOptions) error {
	const maxAttempts = 10
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		lastErr = bootstrapOnce(ctx, client, opts)
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
		delay := time.Duration(attempt) * time.Second
		if delay > 5*time.Second {
			delay = 5 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	return fmt.Errorf("qdrant: bootstrap collection %q: %w", opts.Collection, lastErr)
}

func bootstrapOnce(ctx context.Context, client *qdrant.Client, opts QdrantOptions) error {
	exists, err := client.CollectionExists(ctx, opts.Collection)
	if err != nil {
		return fmt.Errorf("check collection: %w", err)
	}
	if exists {
		return nil
	}
	if err := client.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: opts.Collection,
		VectorsConfig: qdrant.NewVectorsConfig(&qdrant.VectorParams{
			Size:     uint64(opts.Dimension),
			Distance: qdrant.Distance_Cosine,
		}),
	}); err != nil {
		return fmt.Errorf("create collection: %w", err)
	}
	// Keyword index on dataset_id keeps per-dataset filtering fast.
	if _, err := client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: opts.Collection,
		FieldName:      "dataset_id",
		FieldType:      qdrant.FieldType_FieldTypeKeyword.Enum(),
	}); err != nil {
		return fmt.Errorf("create field index: %w", err)
	}
	return nil
}

// Upsert inserts or replaces chunk vectors with ownership metadata.
func (s *QdrantStore) Upsert(ctx context.Context, points []Point) error {
	if len(points) == 0 {
		return nil
	}
	if err := s.checkDimensions(points); err != nil {
		return err
	}
	structs := make([]*qdrant.PointStruct, 0, len(points))
	for _, p := range points {
		payload := map[string]*qdrant.Value{
			"chunk_id":    qdrant.NewValueString(p.ID),
			"dataset_id":  qdrant.NewValueString(p.DatasetID),
			"document_id": qdrant.NewValueString(p.DocumentID),
		}
		if len(p.Tags) > 0 {
			items := make([]any, len(p.Tags))
			for i, t := range p.Tags {
				items[i] = t
			}
			if lv, err := qdrant.NewListValue(items); err == nil {
				payload["tags"] = qdrant.NewValueList(lv)
			}
		}
		if len(p.Metadata) > 0 {
			m := make(map[string]any, len(p.Metadata))
			for k, v := range p.Metadata {
				m[k] = v
			}
			if s, err := qdrant.NewStruct(m); err == nil {
				payload["metadata"] = qdrant.NewValueStruct(s)
			}
		}
		structs = append(structs, &qdrant.PointStruct{
			Id:      pointID(p.ID),
			Vectors: qdrant.NewVectors(p.Vectors...),
			Payload: payload,
		})
	}
	// Wait makes the write synchronous: the server returns only after the
	// points are indexed, so a subsequent search sees them immediately.
	if _, err := s.client.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: s.collection,
		Wait:           qdrant.PtrOf(true),
		Points:         structs,
	}); err != nil {
		return fmt.Errorf("qdrant upsert: %w", err)
	}
	return nil
}

// checkDimensions rejects batches whose vector size differs from the
// collection's, with an actionable message instead of a raw gRPC error.
func (s *QdrantStore) checkDimensions(points []Point) error {
	if s.dimension <= 0 {
		return nil
	}
	for _, p := range points {
		if len(p.Vectors) == s.dimension {
			continue
		}
		return fmt.Errorf(
			"qdrant upsert: point %s: vector dimension mismatch: collection %q holds vectors of size %d, but the embedding model produced %d; "+
				"align the model's vector_dimension capability with vector.qdrant.dimension, or recreate the collection with a new name",
			p.ID, s.collection, s.dimension, len(p.Vectors))
	}
	return nil
}

// DeleteByDocument removes all vectors belonging to a document.
func (s *QdrantStore) DeleteByDocument(ctx context.Context, datasetID, documentID string) error {
	filter := &qdrant.Filter{Must: []*qdrant.Condition{
		qdrant.NewMatchKeyword("dataset_id", datasetID),
		qdrant.NewMatchKeyword("document_id", documentID),
	}}
	if _, err := s.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.collection,
		Wait:           qdrant.PtrOf(true),
		Points:         qdrant.NewPointsSelectorFilter(filter),
	}); err != nil {
		return fmt.Errorf("qdrant delete by document: %w", err)
	}
	return nil
}

// UpdatePayload syncs the denormalized tags/metadata of all vectors of a
// document with the current document values without re-embedding:
// the stale fields are deleted first, then the new values are merged in.
func (s *QdrantStore) UpdatePayload(ctx context.Context, datasetID, documentID string, tags []string, metadata map[string]string) error {
	filter := &qdrant.Filter{Must: []*qdrant.Condition{
		qdrant.NewMatchKeyword("dataset_id", datasetID),
		qdrant.NewMatchKeyword("document_id", documentID),
	}}
	// Drop whatever was stored before so removed fields do not linger.
	if _, err := s.client.DeletePayload(ctx, &qdrant.DeletePayloadPoints{
		CollectionName: s.collection,
		Wait:           qdrant.PtrOf(true),
		Keys:           []string{"tags", "metadata"},
		PointsSelector: qdrant.NewPointsSelectorFilter(filter),
	}); err != nil {
		return fmt.Errorf("qdrant delete payload: %w", err)
	}
	if len(tags) == 0 && len(metadata) == 0 {
		return nil
	}
	payload := map[string]*qdrant.Value{}
	if len(tags) > 0 {
		items := make([]any, len(tags))
		for i, t := range tags {
			items[i] = t
		}
		if lv, err := qdrant.NewListValue(items); err == nil {
			payload["tags"] = qdrant.NewValueList(lv)
		}
	}
	if len(metadata) > 0 {
		m := make(map[string]any, len(metadata))
		for k, v := range metadata {
			m[k] = v
		}
		if str, err := qdrant.NewStruct(m); err == nil {
			payload["metadata"] = qdrant.NewValueStruct(str)
		}
	}
	if _, err := s.client.OverwritePayload(ctx, &qdrant.SetPayloadPoints{
		CollectionName: s.collection,
		Wait:           qdrant.PtrOf(true),
		Payload:        payload,
		PointsSelector: qdrant.NewPointsSelectorFilter(filter),
	}); err != nil {
		return fmt.Errorf("qdrant overwrite payload: %w", err)
	}
	return nil
}

// DeleteByDataset removes all vectors belonging to a dataset.
func (s *QdrantStore) DeleteByDataset(ctx context.Context, datasetID string) error {
	filter := &qdrant.Filter{Must: []*qdrant.Condition{
		qdrant.NewMatchKeyword("dataset_id", datasetID),
	}}
	if _, err := s.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.collection,
		Wait:           qdrant.PtrOf(true),
		Points:         qdrant.NewPointsSelectorFilter(filter),
	}); err != nil {
		return fmt.Errorf("qdrant delete by dataset: %w", err)
	}
	return nil
}

// Search returns the topK most similar points within a dataset.
//
// Tag/metadata/threshold filters are evaluated by Qdrant itself. Vectors
// upserted before tag/metadata payloads existed will no longer match those
// filters and must be re-ingested.
func (s *QdrantStore) Search(ctx context.Context, datasetID string, query []float32, topK int, opts SearchOptions) ([]Hit, error) {
	if topK <= 0 {
		topK = 10
	}
	must := []*qdrant.Condition{
		qdrant.NewMatchKeyword("dataset_id", datasetID),
	}
	if len(opts.Tags) > 0 {
		must = append(must, qdrant.NewMatchKeywords("tags", opts.Tags...))
	}
	for k, v := range opts.Metadata {
		must = append(must, qdrant.NewMatchKeyword("metadata."+k, v))
	}
	var scoreThreshold *float32
	if opts.ScoreThreshold > 0 {
		st := float32(opts.ScoreThreshold)
		scoreThreshold = qdrant.PtrOf(st)
	}
	scored, err := s.client.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.collection,
		Query:          qdrant.NewQueryDense(query),
		Filter:         &qdrant.Filter{Must: must},
		ScoreThreshold: scoreThreshold,
		Limit:          qdrant.PtrOf(uint64(topK)),
		WithPayload:    qdrant.NewWithPayloadEnable(true),
	})
	if err != nil {
		return nil, fmt.Errorf("qdrant search: %w", err)
	}
	hits := make([]Hit, 0, len(scored))
	for _, sp := range scored {
		chunkID := payloadString(sp.Payload, "chunk_id")
		if chunkID == "" {
			continue
		}
		hits = append(hits, Hit{ChunkID: chunkID, Score: float64(sp.Score)})
	}
	return hits, nil
}

// Close tears down the client connections.
func (s *QdrantStore) Close() error { return s.client.Close() }

// pointID derives a deterministic UUID from a sift object ID so upserts are
// idempotent. The original ID travels in the payload.
func pointID(id string) *qdrant.PointId {
	h := sha1.Sum([]byte(id))
	b := h[:16]
	b[6] = (b[6] & 0x0f) | 0x50 // UUID version 5
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	x := hex.EncodeToString(b)
	uuid := x[0:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:32]
	return &qdrant.PointId{PointIdOptions: &qdrant.PointId_Uuid{Uuid: uuid}}
}

func payloadString(p map[string]*qdrant.Value, key string) string {
	if v, ok := p[key]; ok {
		return v.GetStringValue()
	}
	return ""
}

var _ VectorStore = (*QdrantStore)(nil)
