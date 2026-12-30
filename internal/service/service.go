// Package service implements the business logic layer. Handlers translate
// HTTP to service calls; services orchestrate store, vector, llm and
// pipeline components.
package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/pipeline"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

// Services bundles all service instances shared by HTTP handlers.
type Services struct {
	Models    *ModelService
	Datasets  *DatasetService
	Documents *DocumentService
	Search    *SearchService
	QA        *QAService
}

// Deps are the dependencies every service needs.
type Deps struct {
	Store            store.Store
	Vectors          vector.VectorStore
	Objects          object.ObjectStore
	LLM              *llm.FactoryImpl
	Pipeline         *pipeline.Pipeline
	Logger           *slog.Logger
	MaxTopK          int
	SearchMultiplier int
}

// New builds all services from shared dependencies.
func New(d Deps) *Services {
	search := &SearchService{deps: d}
	return &Services{
		Models:    &ModelService{deps: d},
		Datasets:  &DatasetService{deps: d},
		Documents: &DocumentService{deps: d},
		Search:    search,
		QA:        &QAService{deps: d, search: search},
	}
}

// ---------------------------------------------------------------------------
// Model service
// ---------------------------------------------------------------------------

// ModelService manages AI model records.
type ModelService struct{ deps Deps }

// CreateRequest creates a model.
type CreateRequest struct {
	Name         string
	Description  string
	ModelType    string
	Provider     string
	ModelName    string
	Config       model.AIModelConfig
	Capabilities model.ModelCapabilities
	IsDefault    bool
}

// UpdateRequest patch-updates a model (pointer fields = set).
type UpdateRequest struct {
	Name         *string
	Description  *string
	Provider     *string
	ModelName    *string
	Config       *model.AIModelConfig
	Capabilities *model.ModelCapabilities
	Status       *string
	IsDefault    *bool
	IsActive     *bool
}

// Create validates and persists a new model.
func (s *ModelService) Create(ctx context.Context, req *CreateRequest) (*model.AIModel, error) {
	if req.Name == "" || req.ModelType == "" || req.ModelName == "" {
		return nil, model.BadRequest("name, model_type and model_name are required")
	}
	switch req.ModelType {
	case model.ModelTypeChat, model.ModelTypeEmbedding, model.ModelTypeReranker, model.ModelTypeVision:
	default:
		return nil, model.BadRequest("invalid model_type %q", req.ModelType)
	}

	m := &model.AIModel{
		ID:           model.NewID("mdl"),
		Name:         req.Name,
		Description:  req.Description,
		ModelType:    req.ModelType,
		Provider:     req.Provider,
		ModelName:    req.ModelName,
		Config:       req.Config,
		Capabilities: req.Capabilities,
		Status:       "active",
		IsDefault:    req.IsDefault,
		IsActive:     true,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	if err := s.deps.Store.SaveModel(ctx, m); err != nil {
		return nil, model.Internal(err)
	}
	if m.IsDefault {
		if err := s.clearOtherDefaults(ctx, m.ID, m.ModelType); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// List returns filtered models.
func (s *ModelService) List(ctx context.Context, modelType, provider, status string) ([]model.AIModel, error) {
	list, err := s.deps.Store.ListModels(ctx, store.ModelFilter{
		ModelType: modelType, Provider: provider, Status: status,
	})
	if err != nil {
		return nil, model.Internal(err)
	}
	return list, nil
}

// Get returns one model.
func (s *ModelService) Get(ctx context.Context, id string) (*model.AIModel, error) {
	m, err := s.deps.Store.GetModel(ctx, id)
	if err != nil {
		return nil, mapStoreErr(err, "model")
	}
	return m, nil
}

// Update applies partial updates.
func (s *ModelService) Update(ctx context.Context, id string, req *UpdateRequest) (*model.AIModel, error) {
	if _, err := s.deps.Store.GetModel(ctx, id); err != nil {
		return nil, mapStoreErr(err, "model")
	}
	if err := s.deps.Store.UpdateModel(ctx, id, func(m *model.AIModel) {
		if req.Name != nil {
			m.Name = *req.Name
		}
		if req.Description != nil {
			m.Description = *req.Description
		}
		if req.Provider != nil {
			m.Provider = *req.Provider
		}
		if req.ModelName != nil {
			m.ModelName = *req.ModelName
		}
		if req.Config != nil {
			m.Config = *req.Config
		}
		if req.Capabilities != nil {
			m.Capabilities = *req.Capabilities
		}
		if req.Status != nil {
			m.Status = *req.Status
		}
		if req.IsActive != nil {
			m.IsActive = *req.IsActive
		}
		if req.IsDefault != nil {
			m.IsDefault = *req.IsDefault
		}
	}); err != nil {
		return nil, mapStoreErr(err, "model")
	}
	s.deps.LLM.Invalidate(id)
	if req.IsDefault != nil && *req.IsDefault {
		existing, err := s.deps.Store.GetModel(ctx, id)
		if err != nil {
			return nil, mapStoreErr(err, "model")
		}
		if err := s.clearOtherDefaults(ctx, id, existing.ModelType); err != nil {
			return nil, err
		}
	}
	return s.deps.Store.GetModel(ctx, id)
}

// clearOtherDefaults demotes every model of the same type except keepID,
// guaranteeing at most one default per model type.
func (s *ModelService) clearOtherDefaults(ctx context.Context, keepID, modelType string) error {
	list, err := s.deps.Store.ListModels(ctx, store.ModelFilter{ModelType: modelType})
	if err != nil {
		return model.Internal(err)
	}
	for i := range list {
		if list[i].ID == keepID || !list[i].IsDefault {
			continue
		}
		if err := s.deps.Store.UpdateModel(ctx, list[i].ID, func(m *model.AIModel) {
			m.IsDefault = false
		}); err != nil {
			return model.Internal(err)
		}
		s.deps.LLM.Invalidate(list[i].ID)
	}
	return nil
}

// Delete removes a model.
func (s *ModelService) Delete(ctx context.Context, id string) error {
	if err := s.deps.Store.DeleteModel(ctx, id); err != nil {
		return mapStoreErr(err, "model")
	}
	return nil
}

// UpsertRequest finds by (provider, model_name, api_base) or creates.
type UpsertRequest struct {
	Name         string
	Description  string
	ModelType    string
	Provider     string
	ModelName    string
	Config       model.AIModelConfig
	Capabilities model.ModelCapabilities
	IsDefault    bool
}

// UpsertResult reports whether the model was created or updated.
type UpsertResult struct {
	Action string         `json:"action"`
	Model  *model.AIModel `json:"model"`
}

// Upsert creates or updates a model matched by endpoint.
func (s *ModelService) Upsert(ctx context.Context, req *UpsertRequest) (*UpsertResult, error) {
	existing, err := s.deps.Store.FindModelByEndpoint(ctx, req.Provider, req.ModelName, req.Config.APIBase)
	if err == nil {
		m, err := s.Update(ctx, existing.ID, &UpdateRequest{
			Name:         &req.Name,
			Description:  &req.Description,
			Config:       &req.Config,
			Capabilities: &req.Capabilities,
			IsDefault:    &req.IsDefault,
			IsActive:     boolPtr(true),
		})
		if err != nil {
			return nil, err
		}
		return &UpsertResult{Action: "updated", Model: m}, nil
	}
	if err != model.ErrNotFound {
		return nil, model.Internal(err)
	}
	name := req.Name
	if name == "" {
		name = req.ModelName
	}
	m, err := s.Create(ctx, &CreateRequest{
		Name: name, Description: req.Description,
		ModelType: req.ModelType, Provider: req.Provider, ModelName: req.ModelName,
		Config: req.Config, Capabilities: req.Capabilities, IsDefault: req.IsDefault,
	})
	if err != nil {
		return nil, err
	}
	return &UpsertResult{Action: "created", Model: m}, nil
}

// CheckRequest validates a model configuration.
type CheckRequest struct {
	Provider  string
	ModelName string
	Config    model.AIModelConfig
}

// CheckResult is the validation outcome.
type CheckResult struct {
	Valid     bool   `json:"valid"`
	Error     string `json:"error,omitempty"`
	ModelInfo any    `json:"model_info,omitempty"`
}

// Check probes the provider with the given configuration.
func (s *ModelService) Check(ctx context.Context, req *CheckRequest) (*CheckResult, error) {
	err := s.deps.LLM.Check(ctx, req.Provider, req.ModelName, req.Config)
	if err != nil {
		return &CheckResult{Valid: false, Error: err.Error()}, nil
	}
	return &CheckResult{Valid: true}, nil
}

// ---------------------------------------------------------------------------
// Dataset service
// ---------------------------------------------------------------------------

// DatasetService manages datasets.
type DatasetService struct{ deps Deps }

// CreateDatasetRequest creates a dataset.
type CreateDatasetRequest struct {
	Name            string
	Description     string
	DenseModelID    *string
	SparseModelID   *string
	AnalysisModelID *string
	RerankerModelID *string
	VisionModelID   *string
	Config          model.DatasetConfig
}

// UpdateDatasetRequest partial-updates a dataset.
type UpdateDatasetRequest struct {
	Name            *string
	Description     *string
	DenseModelID    *string
	SparseModelID   *string
	AnalysisModelID *string
	RerankerModelID *string
	VisionModelID   *string
	Config          *model.DatasetConfig
	Status          *string
}

// Create persists a new dataset.
func (s *DatasetService) Create(ctx context.Context, req *CreateDatasetRequest) (*model.Dataset, error) {
	if req.Name == "" {
		return nil, model.BadRequest("name is required")
	}
	if req.DenseModelID != nil {
		if _, err := s.deps.Store.GetModel(ctx, *req.DenseModelID); err != nil {
			return nil, model.BadRequest("dense_model_id not found")
		}
	}
	cfg := req.Config
	if cfg.ChunkSize <= 0 {
		cfg.ChunkSize = 512
	}
	if cfg.ChunkOverlap < 0 || cfg.ChunkOverlap >= cfg.ChunkSize {
		cfg.ChunkOverlap = cfg.ChunkSize / 10
	}
	d := &model.Dataset{
		ID:              model.NewID("ds"),
		Name:            req.Name,
		Description:     req.Description,
		DenseModelID:    deref(req.DenseModelID),
		SparseModelID:   req.SparseModelID,
		AnalysisModelID: req.AnalysisModelID,
		RerankerModelID: req.RerankerModelID,
		VisionModelID:   req.VisionModelID,
		Config:          cfg,
		Status:          "active",
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	if err := s.deps.Store.SaveDataset(ctx, d); err != nil {
		return nil, model.Internal(err)
	}
	return d, nil
}

// List returns datasets filtered by status.
func (s *DatasetService) List(ctx context.Context, status string) ([]model.Dataset, error) {
	list, err := s.deps.Store.ListDatasets(ctx, status)
	if err != nil {
		return nil, model.Internal(err)
	}
	return list, nil
}

// Get returns a dataset.
func (s *DatasetService) Get(ctx context.Context, id string) (*model.Dataset, error) {
	d, err := s.deps.Store.GetDataset(ctx, id)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	return d, nil
}

// Update applies partial dataset updates.
func (s *DatasetService) Update(ctx context.Context, id string, req *UpdateDatasetRequest) (*model.Dataset, error) {
	if _, err := s.deps.Store.GetDataset(ctx, id); err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	err := s.deps.Store.UpdateDataset(ctx, id, func(d *model.Dataset) {
		if req.Name != nil {
			d.Name = *req.Name
		}
		if req.Description != nil {
			d.Description = *req.Description
		}
		if req.DenseModelID != nil {
			d.DenseModelID = *req.DenseModelID
		}
		if req.SparseModelID != nil {
			d.SparseModelID = req.SparseModelID
		}
		if req.AnalysisModelID != nil {
			d.AnalysisModelID = req.AnalysisModelID
		}
		if req.RerankerModelID != nil {
			d.RerankerModelID = req.RerankerModelID
		}
		if req.VisionModelID != nil {
			d.VisionModelID = req.VisionModelID
		}
		if req.Config != nil {
			d.Config = *req.Config
		}
		if req.Status != nil {
			d.Status = *req.Status
		}
	})
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	return s.deps.Store.GetDataset(ctx, id)
}

// Delete removes a dataset with its documents, chunks and vectors.
func (s *DatasetService) Delete(ctx context.Context, id string) error {
	if _, err := s.deps.Store.GetDataset(ctx, id); err != nil {
		return mapStoreErr(err, "dataset")
	}
	// Fail fast: deleting vectors first ensures a backend failure leaves
	// the dataset intact so the client can retry, instead of silently
	// orphaning vectors forever.
	if err := s.deps.Vectors.DeleteByDataset(ctx, id); err != nil {
		return model.Internal(err)
	}
	if err := s.deps.Store.DeleteChunksByDataset(ctx, id); err != nil {
		return model.Internal(err)
	}
	if err := s.deps.Store.DeleteDataset(ctx, id); err != nil {
		return mapStoreErr(err, "dataset")
	}
	return nil
}

// Stats aggregates dataset statistics.
func (s *DatasetService) Stats(ctx context.Context, id string) (*model.DatasetStats, error) {
	d, err := s.deps.Store.GetDataset(ctx, id)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	counts := s.deps.Store.CountDocumentsByStatus(ctx, id)
	size, err := s.deps.Store.SumDocumentSize(ctx, id)
	if err != nil {
		return nil, model.Internal(err)
	}
	var total int64
	for _, n := range counts {
		total += n
	}
	return &model.DatasetStats{
		Dataset:        *d,
		TotalDocuments: total,
		PendingDocs:    counts[model.DocStatusPending],
		ProcessingDocs: counts[model.DocStatusProcessing],
		CompletedDocs:  counts[model.DocStatusCompleted],
		FailedDocs:     counts[model.DocStatusFailed],
		TotalFileSize:  size,
	}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func mapStoreErr(err error, what string) error {
	if err == model.ErrNotFound {
		return model.NotFound("%s not found", what)
	}
	return model.Internal(err)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func boolPtr(b bool) *bool { return &b }
