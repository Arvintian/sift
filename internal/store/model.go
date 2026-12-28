package store

import (
	"context"

	"gorm.io/gorm"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// AI model operations
// ---------------------------------------------------------------------------

// SaveModel inserts a model, clearing other defaults of the same type in one
// transaction.
func (s *GormStore) SaveModel(ctx context.Context, m *model.AIModel) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if m.IsDefault {
			if err := tx.Model(&modelEntity{}).
				Where("model_type = ? AND id <> ?", m.ModelType, m.ID).
				Update("is_default", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(modelToEntity(m)).Error
	})
}

// UpdateModel loads the model, applies fn and saves the result.
func (s *GormStore) UpdateModel(ctx context.Context, id string, fn func(*model.AIModel)) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e modelEntity
		if err := tx.First(&e, "id = ?", id).Error; err != nil {
			return mapGormErr(err)
		}
		m := e.toModel()
		fn(m)
		saved := modelToEntity(m)
		saved.ID = e.ID
		saved.CreatedAt = e.CreatedAt
		return tx.Save(saved).Error
	})
}

// GetModel returns a model by ID.
func (s *GormStore) GetModel(ctx context.Context, id string) (*model.AIModel, error) {
	var e modelEntity
	if err := s.db.WithContext(ctx).First(&e, "id = ?", id).Error; err != nil {
		return nil, mapGormErr(err)
	}
	return e.toModel(), nil
}

// ListModels returns models matching the filter.
func (s *GormStore) ListModels(ctx context.Context, f ModelFilter) ([]model.AIModel, error) {
	q := s.db.WithContext(ctx).Model(&modelEntity{})
	if f.ModelType != "" {
		q = q.Where("model_type = ?", f.ModelType)
	}
	if f.Provider != "" {
		q = q.Where("provider = ?", f.Provider)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	var entities []modelEntity
	if err := q.Order("created_at").Find(&entities).Error; err != nil {
		return nil, err
	}
	out := make([]model.AIModel, 0, len(entities))
	for _, e := range entities {
		out = append(out, *e.toModel())
	}
	return out, nil
}

// DeleteModel removes a model by ID.
func (s *GormStore) DeleteModel(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Delete(&modelEntity{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return model.ErrNotFound
	}
	return nil
}

// FindDefaultModel returns the active default model of a type.
func (s *GormStore) FindDefaultModel(ctx context.Context, modelType string) (*model.AIModel, error) {
	var e modelEntity
	err := s.db.WithContext(ctx).
		Where("model_type = ? AND is_default = ? AND is_active = ?", modelType, true, true).
		First(&e).Error
	if err != nil {
		return nil, mapGormErr(err)
	}
	return e.toModel(), nil
}

// FindModelByEndpoint matches a model by provider, model name and API base.
func (s *GormStore) FindModelByEndpoint(ctx context.Context, provider, modelName, apiBase string) (*model.AIModel, error) {
	var matches []modelEntity
	err := s.db.WithContext(ctx).
		Where("provider = ? AND model_name = ?", provider, modelName).
		Find(&matches).Error
	if err != nil {
		return nil, err
	}
	for _, e := range matches {
		var cfg model.AIModelConfig
		fromJSON(e.Config, &cfg)
		if cfg.APIBase == apiBase {
			return e.toModel(), nil
		}
	}
	return nil, model.ErrNotFound
}
