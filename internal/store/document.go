package store

import (
	"context"

	"gorm.io/gorm"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// document operations
// ---------------------------------------------------------------------------

// SaveDocument inserts a document.
func (s *GormStore) SaveDocument(ctx context.Context, doc *model.Document) error {
	return s.db.WithContext(ctx).Create(documentToEntity(doc)).Error
}

// UpdateDocument loads the document, applies fn and saves the result.
func (s *GormStore) UpdateDocument(ctx context.Context, id string, fn func(*model.Document)) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e documentEntity
		if err := tx.First(&e, "id = ?", id).Error; err != nil {
			return mapGormErr(err)
		}
		doc := e.toModel()
		fn(doc)
		saved := documentToEntity(doc)
		saved.ID = e.ID
		saved.CreatedAt = e.CreatedAt
		return tx.Save(saved).Error
	})
}

// GetDocument returns a document by ID.
func (s *GormStore) GetDocument(ctx context.Context, id string) (*model.Document, error) {
	var e documentEntity
	if err := s.db.WithContext(ctx).First(&e, "id = ?", id).Error; err != nil {
		return nil, mapGormErr(err)
	}
	return e.toModel(), nil
}

// ListDocuments returns a filtered, optionally paginated document page.
func (s *GormStore) ListDocuments(ctx context.Context, f DocumentFilter) (*DocumentPage, error) {
	q := s.db.WithContext(ctx).Model(&documentEntity{}).Where("dataset_id = ?", f.DatasetID)
	if len(f.DocumentIDs) > 0 {
		q = q.Where("id IN ?", f.DocumentIDs)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}

	q = q.Order("created_at")
	if f.Page > 0 && f.PageSize > 0 {
		q = q.Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize)
	}

	var entities []documentEntity
	if err := q.Find(&entities).Error; err != nil {
		return nil, err
	}
	docs := make([]model.Document, 0, len(entities))
	for _, e := range entities {
		docs = append(docs, *e.toModel())
	}
	return &DocumentPage{Documents: docs, Total: total}, nil
}

// DeleteDocument removes a document and its chunks.
func (s *GormStore) DeleteDocument(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Delete(&documentEntity{}, "id = ?", id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return model.ErrNotFound
		}
		return tx.Where("document_id = ?", id).Delete(&chunkEntity{}).Error
	})
}

// CountDocumentsByStatus counts documents per status within a dataset.
func (s *GormStore) CountDocumentsByStatus(_ context.Context, datasetID string) map[string]int64 {
	var rows []struct {
		Status string
		N      int64
	}
	s.db.Model(&documentEntity{}).
		Select("status, COUNT(*) as n").
		Where("dataset_id = ?", datasetID).
		Group("status").Scan(&rows)
	counts := map[string]int64{}
	for _, r := range rows {
		counts[r.Status] = r.N
	}
	return counts
}

// SumDocumentSize sums file sizes within a dataset.
func (s *GormStore) SumDocumentSize(_ context.Context, datasetID string) (int64, error) {
	var total int64
	err := s.db.Model(&documentEntity{}).
		Where("dataset_id = ?", datasetID).
		Select("COALESCE(SUM(file_size), 0)").Scan(&total).Error
	return total, err
}
