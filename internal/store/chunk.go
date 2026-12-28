package store

import (
	"context"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// chunk operations
// ---------------------------------------------------------------------------

// SaveChunks upserts chunks.
func (s *GormStore) SaveChunks(_ context.Context, chunks []model.Chunk) error {
	if len(chunks) == 0 {
		return nil
	}
	entities := make([]chunkEntity, 0, len(chunks))
	for _, c := range chunks {
		entities = append(entities, chunkEntity{
			ID: c.ID, DocumentID: c.DocumentID, DatasetID: c.DatasetID,
			SectionTitle: c.SectionTitle, Content: c.Content, Seq: c.Seq,
			Metadata: toJSON(c.Metadata),
		})
	}
	return s.db.CreateInBatches(entities, 100).Error
}

// ListChunks returns chunks by IDs.
func (s *GormStore) ListChunks(_ context.Context, ids []string) ([]model.Chunk, error) {
	if len(ids) == 0 {
		return []model.Chunk{}, nil
	}
	var entities []chunkEntity
	if err := s.db.Where("id IN ?", ids).Find(&entities).Error; err != nil {
		return nil, err
	}
	out := make([]model.Chunk, 0, len(entities))
	for _, e := range entities {
		out = append(out, e.toModel())
	}
	return out, nil
}

// ListChunksByDocument returns a document's chunks ordered by sequence.
func (s *GormStore) ListChunksByDocument(_ context.Context, datasetID, documentID string) ([]model.Chunk, error) {
	var entities []chunkEntity
	err := s.db.Where("dataset_id = ? AND document_id = ?", datasetID, documentID).
		Order("seq").Find(&entities).Error
	if err != nil {
		return nil, err
	}
	out := make([]model.Chunk, 0, len(entities))
	for _, e := range entities {
		out = append(out, e.toModel())
	}
	return out, nil
}

// DeleteChunksByDocument removes all chunks of a document.
func (s *GormStore) DeleteChunksByDocument(_ context.Context, documentID string) error {
	return s.db.Where("document_id = ?", documentID).Delete(&chunkEntity{}).Error
}

// DeleteChunksByDataset removes all chunks of a dataset.
func (s *GormStore) DeleteChunksByDataset(_ context.Context, datasetID string) error {
	return s.db.Where("dataset_id = ?", datasetID).Delete(&chunkEntity{}).Error
}
