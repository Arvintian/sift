// Package model defines the sift domain types and their API JSON contract.
package model

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// NewID returns a random hex identifier with the given prefix.
func NewID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

// ---------------------------------------------------------------------------
// AI models
// ---------------------------------------------------------------------------

// ModelType classifies an AI model.
type ModelType = string

const (
	ModelTypeChat      = "chat"
	ModelTypeEmbedding = "embedding"
)

// AIModel is an AI model record.
type AIModel struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	ModelType    string            `json:"model_type"`
	Provider     string            `json:"provider"`
	ModelName    string            `json:"model_name"`
	Config       AIModelConfig     `json:"config"`
	Capabilities ModelCapabilities `json:"capabilities"`
	Status       string            `json:"status"`
	IsDefault    bool              `json:"is_default"`
	IsActive     bool              `json:"is_active"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// AIModelConfig holds provider credentials and generation parameters.
type AIModelConfig struct {
	APIKey  string `json:"api_key,omitempty"`
	APIBase string `json:"api_base,omitempty"`

	Temperature *float64 `json:"temperature,omitempty"`
	MaxTokens   *int     `json:"max_tokens,omitempty"`
	// EnableThinking controls reasoning-model thinking mode (Qwen/DashScope
	// and compatible deployments). Nil means "unset": the parameter is not
	// sent at all, which keeps providers that reject unknown arguments
	// (e.g. OpenAI proper) working.
	EnableThinking *bool `json:"enable_thinking,omitempty"`
	// RewriteThinking independently controls thinking mode for the QA
	// query-rewrite call. Nil means "unset": nothing is sent and the
	// provider default applies. Independent of EnableThinking.
	RewriteThinking  *bool    `json:"rewrite_thinking,omitempty"`
	TopP             *float64 `json:"top_p,omitempty"`
	FrequencyPenalty *float64 `json:"frequency_penalty,omitempty"`
	PresencePenalty  *float64 `json:"presence_penalty,omitempty"`

	Timeout         int                    `json:"timeout,omitempty"`
	MaxRetries      int                    `json:"max_retries,omitempty"`
	CustomHeaders   map[string]string      `json:"custom_headers,omitempty"`
	ExtraParameters map[string]interface{} `json:"extra_parameters,omitempty"`
}

// ModelCapabilities describes model capabilities.
type ModelCapabilities struct {
	VectorDimension   *int     `json:"vector_dimension,omitempty"`
	MaxInputTokens    *int     `json:"max_input_tokens,omitempty"`
	SupportsBatch     *bool    `json:"supports_batch,omitempty"`
	SupportsStreaming *bool    `json:"supports_streaming,omitempty"`
	SupportsFunctions *bool    `json:"supports_functions,omitempty"`
	ContextWindow     *int     `json:"context_window,omitempty"`
	MaxOutputTokens   *int     `json:"max_output_tokens,omitempty"`
	CostPer1KTokens   *float64 `json:"cost_per_1k_tokens,omitempty"`
}

// ---------------------------------------------------------------------------
// Datasets
// ---------------------------------------------------------------------------

// Dataset groups documents and their index configuration.
type Dataset struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	DenseModelID    string        `json:"dense_model_id"`
	AnalysisModelID *string       `json:"analysis_model_id,omitempty"`
	Config          DatasetConfig `json:"config"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// DatasetConfig controls chunking and indexing.
type DatasetConfig struct {
	ChunkSize    int                    `json:"chunk_size"`
	ChunkOverlap int                    `json:"chunk_overlap"`
	IndexParams  map[string]interface{} `json:"index_params,omitempty"`
}

// DatasetStats is the aggregate statistics of a dataset.
type DatasetStats struct {
	Dataset        Dataset `json:"dataset"`
	TotalDocuments int64   `json:"total_documents"`
	PendingDocs    int64   `json:"pending_docs"`
	ProcessingDocs int64   `json:"processing_docs"`
	CompletedDocs  int64   `json:"completed_docs"`
	FailedDocs     int64   `json:"failed_docs"`
	TotalFileSize  int64   `json:"total_file_size"`
}

// ---------------------------------------------------------------------------
// Documents
// ---------------------------------------------------------------------------

// Document statuses.
const (
	DocStatusPending    = "pending"
	DocStatusProcessing = "processing"
	DocStatusCompleted  = "completed"
	DocStatusFailed     = "failed"
)

// Document is an uploaded file inside a dataset.
type Document struct {
	ID          string         `json:"id"`
	DatasetID   string         `json:"dataset_id"`
	Title       string         `json:"title"`
	Filename    string         `json:"filename"`
	FilePath    string         `json:"file_path"`
	FileHash    string         `json:"file_hash"`
	FileSize    int64          `json:"file_size"`
	Metadata    map[string]any `json:"metadata"`
	Tags        []string       `json:"tags"`
	Status      string         `json:"status"`
	ProgressMsg string         `json:"progress_msg,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// Chunk is an indexed piece of a document.
type Chunk struct {
	ID           string         `json:"id"`
	DocumentID   string         `json:"document_id"`
	DatasetID    string         `json:"dataset_id"`
	SectionTitle string         `json:"section_title"`
	Content      string         `json:"content"`
	Seq          int            `json:"seq"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// ---------------------------------------------------------------------------
// Jobs (persistent cross-instance pipeline queue)
// ---------------------------------------------------------------------------

// Job statuses.
const (
	JobStatusPending = "pending"
	JobStatusRunning = "running"
	JobStatusDone    = "done"
	JobStatusFailed  = "failed"
)

// Job types.
const (
	JobTypeIngest = "ingest"
)

// Job is a unit of async work stored in the shared queue. Workers lease
// pending jobs; stale leases are recovered by other instances.
type Job struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Payload     string    `json:"payload"` // e.g. document ID for ingest jobs
	Status      string    `json:"status"`
	Attempts    int       `json:"attempts"`
	MaxAttempts int       `json:"max_attempts"`
	Error       string    `json:"error,omitempty"`
	LockedBy    string    `json:"locked_by,omitempty"`
	LockedUntil time.Time `json:"locked_until,omitempty"`
	AvailableAt time.Time `json:"available_at"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ---------------------------------------------------------------------------
// Search / QA
// ---------------------------------------------------------------------------

// ChatMessage is a conversation turn.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// ReasoningContent carries the model's thinking text on assistant
	// turns echoed back by clients. Providers that support it (DeepSeek,
	// DashScope Qwen, ...) accept it in history; it is only serialized
	// when non-empty so providers without the concept are unaffected.
	ReasoningContent string `json:"reasoning_content,omitempty"`
}

// SearchResult is one retrieved chunk.
type SearchResult struct {
	ChunkID       string         `json:"chunk_id"`
	DocumentID    string         `json:"document_id"`
	DocumentTitle string         `json:"document_title"`
	SectionTitle  string         `json:"section_title"`
	Content       string         `json:"content"`
	Score         float64        `json:"score"`
	Metadata      map[string]any `json:"metadata"`
	Tags          []string       `json:"tags"`
	Highlights    []string       `json:"highlights,omitempty"`
}

// SearchResponse is the retrieval response payload.
type SearchResponse struct {
	Query     string         `json:"query"`
	Results   []SearchResult `json:"results"`
	Total     int            `json:"total"`
	LatencyMs int64          `json:"latency_ms"`
}
