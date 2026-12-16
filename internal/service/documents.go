package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"time"

	"sift/internal/model"
	"sift/internal/pipeline"
	"sift/internal/store"
)

// DocumentService manages documents inside datasets.
type DocumentService struct{ deps Deps }

// UploadRequest is a document upload (file already buffered by the handler).
type UploadRequest struct {
	DatasetID       string
	DocumentID      string // when set, replaces the existing document
	FileName        string
	Content         []byte
	Title           string
	Tags            []string
	Metadata        map[string]any
	ExtractKeywords bool
	KeywordsOnly    bool
}

// UploadResponse mirrors the SDK's UploadDocumentResponse.
type UploadResponse struct {
	DocumentID string `json:"document_id"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	Filename   string `json:"filename"`
	Title      string `json:"title"`
	Size       int64  `json:"size"`
}

// MaxUploadSize bounds a single upload (64 MiB).
const MaxUploadSize = 64 << 20

// Upload stores the raw file, records the document and enqueues ingestion.
func (s *DocumentService) Upload(ctx context.Context, req *UploadRequest) (*UploadResponse, error) {
	if req.FileName == "" {
		return nil, model.BadRequest("filename is required")
	}
	if len(req.Content) == 0 {
		return nil, model.BadRequest("empty file")
	}
	if int64(len(req.Content)) > MaxUploadSize {
		return nil, model.BadRequest("file exceeds %d bytes", MaxUploadSize)
	}
	ds, err := s.deps.Store.GetDataset(ctx, req.DatasetID)
	if err != nil {
		return nil, mapStoreErr(err, "dataset")
	}

	hash := sha256Sum(req.Content)
	docID := req.DocumentID
	replacing := false
	if docID != "" {
		existing, err := s.deps.Store.GetDocument(ctx, docID)
		if err != nil {
			return nil, mapStoreErr(err, "document")
		}
		if existing.DatasetID != req.DatasetID {
			return nil, model.BadRequest("document does not belong to dataset")
		}
		replacing = true
		// remove stale index and old file
		_ = s.deps.Vectors.DeleteByDocument(ctx, ds.ID, docID)
		_ = s.deps.Store.DeleteChunksByDocument(ctx, docID)
		_ = s.deps.Objects.Delete(existing.FilePath)
	} else {
		docID = model.NewID("doc")
	}

	objPath := path.Join("datasets", ds.ID, docID, sanitizeName(req.FileName))
	if _, err := s.deps.Objects.Put(objPath, bytes.NewReader(req.Content)); err != nil {
		return nil, model.Internal(err)
	}

	title := req.Title
	if title == "" {
		title = strings.TrimSuffix(req.FileName, path.Ext(req.FileName))
	}

	tags := req.Tags
	if tags == nil {
		tags = []string{}
	}
	metadata := req.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}

	now := time.Now()
	if replacing {
		err = s.deps.Store.UpdateDocument(ctx, docID, func(d *model.Document) {
			d.Title = title
			d.Filename = req.FileName
			d.FilePath = objPath
			d.FileHash = hash
			d.FileSize = int64(len(req.Content))
			d.Tags = tags
			d.Metadata = metadata
			d.Status = model.DocStatusPending
			d.ProgressMsg = "queued for reindex"
		})
	} else {
		doc := &model.Document{
			ID:          docID,
			DatasetID:   ds.ID,
			Title:       title,
			Filename:    req.FileName,
			FilePath:    objPath,
			FileHash:    hash,
			FileSize:    int64(len(req.Content)),
			Metadata:    metadata,
			Tags:        tags,
			Status:      model.DocStatusPending,
			ProgressMsg: "queued",
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err = s.deps.Store.SaveDocument(ctx, doc); err != nil {
			return nil, model.Internal(err)
		}
	}
	if err != nil {
		return nil, mapStoreErr(err, "document")
	}

	if !req.KeywordsOnly {
		if err := s.deps.Pipeline.Submit(ctx, docID); err != nil {
			s.setStatus(ctx, docID, model.DocStatusFailed, err.Error())
			return nil, model.Internal(err)
		}
	}

	msg := "document uploaded"
	if replacing {
		msg = "document updated, reindexing"
	}
	return &UploadResponse{
		DocumentID: docID,
		Status:     model.DocStatusPending,
		Message:    msg,
		Filename:   req.FileName,
		Title:      title,
		Size:       int64(len(req.Content)),
	}, nil
}

// ListQuery narrows a document listing.
type ListQuery struct {
	DatasetID   string
	DocumentIDs []string
	Page        int
	PageSize    int
}

// ListResult is a page of documents.
type ListResult struct {
	Documents []model.Document `json:"documents"`
	Total     int64            `json:"total"`
	Page      int              `json:"page"`
	PageSize  int              `json:"page_size"`
}

// List returns documents of a dataset.
func (s *DocumentService) List(ctx context.Context, q *ListQuery) (*ListResult, error) {
	if _, err := s.deps.Store.GetDataset(ctx, q.DatasetID); err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	page, err := s.deps.Store.ListDocuments(ctx, store.DocumentFilter{
		DatasetID:   q.DatasetID,
		DocumentIDs: q.DocumentIDs,
		Page:        q.Page,
		PageSize:    q.PageSize,
	})
	if err != nil {
		return nil, model.Internal(err)
	}
	if page.Documents == nil {
		page.Documents = []model.Document{}
	}
	return &ListResult{Documents: page.Documents, Total: page.Total, Page: q.Page, PageSize: q.PageSize}, nil
}

// Get returns one document.
func (s *DocumentService) Get(ctx context.Context, datasetID, docID string) (*model.Document, error) {
	doc, err := s.deps.Store.GetDocument(ctx, docID)
	if err != nil {
		return nil, mapStoreErr(err, "document")
	}
	if doc.DatasetID != datasetID {
		return nil, model.NotFound("document not found in dataset")
	}
	return doc, nil
}

// UpdateDocRequest patches metadata/tags of a document.
type UpdateDocRequest struct {
	Metadata map[string]any
	Tags     []string
}

// Update patches document metadata and tags.
func (s *DocumentService) Update(ctx context.Context, datasetID, docID string, req *UpdateDocRequest) (*model.Document, error) {
	if _, err := s.Get(ctx, datasetID, docID); err != nil {
		return nil, err
	}
	err := s.deps.Store.UpdateDocument(ctx, docID, func(d *model.Document) {
		if req.Metadata != nil {
			d.Metadata = req.Metadata
		}
		if req.Tags != nil {
			d.Tags = req.Tags
		}
	})
	if err != nil {
		return nil, mapStoreErr(err, "document")
	}
	return s.deps.Store.GetDocument(ctx, docID)
}

// Delete removes a document with its file, chunks and vectors.
func (s *DocumentService) Delete(ctx context.Context, datasetID, docID string) error {
	ds, err := s.deps.Store.GetDataset(ctx, datasetID)
	if err != nil {
		return mapStoreErr(err, "dataset")
	}
	doc, err := s.deps.Store.GetDocument(ctx, docID)
	if err != nil {
		return mapStoreErr(err, "document")
	}
	if doc.DatasetID != ds.ID {
		return model.NotFound("document not found in dataset")
	}
	_ = s.deps.Vectors.DeleteByDocument(ctx, ds.ID, docID)
	_ = s.deps.Store.DeleteChunksByDocument(ctx, docID)
	_ = s.deps.Objects.Delete(doc.FilePath)
	if err := s.deps.Store.DeleteDocument(ctx, docID); err != nil {
		return mapStoreErr(err, "document")
	}
	return nil
}

// BatchDelete removes multiple documents.
func (s *DocumentService) BatchDelete(ctx context.Context, datasetID string, docIDs []string) error {
	for _, id := range docIDs {
		if err := s.Delete(ctx, datasetID, id); err != nil {
			if appErr, ok := model.AsAppError(err); ok && appErr.Code == 404 {
				continue
			}
			return err
		}
	}
	return nil
}

// ReindexResult reports a reindex submission.
type ReindexResult struct {
	Message    string `json:"message"`
	DocumentID string `json:"document_id"`
}

// Reindex re-submits a document for ingestion.
func (s *DocumentService) Reindex(ctx context.Context, datasetID, docID string) (*ReindexResult, error) {
	doc, err := s.Get(ctx, datasetID, docID)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Pipeline.Submit(ctx, docID); err != nil {
		return nil, model.Internal(err)
	}
	s.setStatus(ctx, docID, model.DocStatusPending, "queued for reindex")
	return &ReindexResult{Message: "document queued for reindex", DocumentID: doc.ID}, nil
}

// ExtractKeywordsIfNeeded runs keyword extraction after completion when the
// upload requested it.
func (s *DocumentService) ExtractKeywordsIfNeeded(ctx context.Context, doc *model.Document) {
	if doc.Metadata == nil {
		doc.Metadata = map[string]any{}
	}
	if _, ok := doc.Metadata["keywords"]; ok {
		return
	}
	raw, err := s.deps.Objects.Get(doc.FilePath)
	if err != nil {
		return
	}
	text := pipeline.ExtractText(doc.Filename, raw)
	kw := pipeline.ExtractKeywords(text, 10)
	_ = s.deps.Store.UpdateDocument(ctx, doc.ID, func(d *model.Document) {
		if d.Metadata == nil {
			d.Metadata = map[string]any{}
		}
		d.Metadata["keywords"] = kw
	})
}

func (s *DocumentService) setStatus(ctx context.Context, docID, status, msg string) {
	_ = s.deps.Store.UpdateDocument(ctx, docID, func(d *model.Document) {
		d.Status = status
		d.ProgressMsg = msg
	})
}

func sha256Sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func sanitizeName(name string) string {
	name = path.Base(name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}
