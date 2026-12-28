package store

import (
	"context"

	"gorm.io/gorm"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// dataset operations
// ---------------------------------------------------------------------------

// SaveDataset inserts a dataset.
func (s *GormStore) SaveDataset(ctx context.Context, d *model.Dataset) error {
	return s.db.WithContext(ctx).Create(datasetToEntity(d)).Error
}

// UpdateDataset loads the dataset, applies fn and saves the result.
func (s *GormStore) UpdateDataset(ctx context.Context, id string, fn func(*model.Dataset)) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e datasetEntity
		if err := tx.First(&e, "id = ?", id).Error; err != nil {
			return mapGormErr(err)
		}
		d := e.toModel()
		fn(d)
		saved := datasetToEntity(d)
		saved.ID = e.ID
		saved.CreatedAt = e.CreatedAt
		return tx.Save(saved).Error
	})
}

// GetDataset returns a dataset by ID.
func (s *GormStore) GetDataset(ctx context.Context, id string) (*model.Dataset, error) {
	var e datasetEntity
	if err := s.db.WithContext(ctx).First(&e, "id = ?", id).Error; err != nil {
		return nil, mapGormErr(err)
	}
	return e.toModel(), nil
}

// ListDatasets returns datasets, optionally filtered by status.
func (s *GormStore) ListDatasets(ctx context.Context, status string) ([]model.Dataset, error) {
	q := s.db.WithContext(ctx).Model(&datasetEntity{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var entities []datasetEntity
	if err := q.Order("created_at").Find(&entities).Error; err != nil {
		return nil, err
	}
	out := make([]model.Dataset, 0, len(entities))
	for _, e := range entities {
		out = append(out, *e.toModel())
	}
	return out, nil
}

// DeleteDataset removes a dataset cascading its documents and chunks.
func (s *GormStore) DeleteDataset(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Delete(&datasetEntity{}, "id = ?", id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return model.ErrNotFound
		}
		if err := tx.Where("dataset_id = ?", id).Delete(&documentEntity{}).Error; err != nil {
			return err
		}
		return tx.Where("dataset_id = ?", id).Delete(&chunkEntity{}).Error
	})
}
