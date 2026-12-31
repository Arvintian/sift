package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/store"
)

// DocumentService manages documents inside datasets.
type DocumentService struct{ deps Deps }

// UploadRequest is a document upload (file already buffered by the handler).
type UploadRequest struct {
	DatasetID  string
	DocumentID string // when set, replaces the existing document
	FileName   string
	Content    []byte
	Title      string
	Tags       []string
	Metadata   map[string]any
}

// UploadResponse is the response payload of a document upload.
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
		if existing.Status == model.DocStatusProcessing {
			// Same reason as Update: the in-flight job holds a stale
			// snapshot and its upsert could overwrite this replace.
			return nil, model.Conflict("document is being processed, retry the upload later")
		}
		replacing = true
		// Remove the stale index and old file before writing the new
		// version; abort on failure so no half-replaced state remains.
		if err := s.removeIndex(ctx, ds.ID, docID); err != nil {
			return nil, err
		}
		if err := s.deps.Objects.Delete(existing.FilePath); err != nil {
			s.deps.Logger.Warn("delete old object file", "path", existing.FilePath, "err", err)
		}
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

	if err := s.deps.Pipeline.Submit(ctx, docID); err != nil {
		s.setStatus(ctx, docID, model.DocStatusFailed, err.Error())
		return nil, model.Internal(err)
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

// Chunks returns the indexed chunks of a document, ordered by sequence.
func (s *DocumentService) Chunks(ctx context.Context, datasetID, docID string) ([]model.Chunk, error) {
	if _, err := s.Get(ctx, datasetID, docID); err != nil {
		return nil, err
	}
	chunks, err := s.deps.Store.ListChunksByDocument(ctx, datasetID, docID)
	if err != nil {
		return nil, model.Internal(err)
	}
	return chunks, nil
}

// Raw returns the original stored bytes of a document.
func (s *DocumentService) Raw(ctx context.Context, datasetID, docID string) ([]byte, *model.Document, error) {
	doc, err := s.Get(ctx, datasetID, docID)
	if err != nil {
		return nil, nil, err
	}
	content, err := s.deps.Objects.Get(doc.FilePath)
	if err != nil {
		return nil, nil, model.NotFound("original file is missing from storage")
	}
	return content, doc, nil
}

// UpdateDocRequest patches metadata/tags of a document.
type UpdateDocRequest struct {
	Metadata map[string]any
	Tags     []string
}

// Update patches document metadata and tags.
func (s *DocumentService) Update(ctx context.Context, datasetID, docID string, req *UpdateDocRequest) (*model.Document, error) {
	doc, err := s.Get(ctx, datasetID, docID)
	if err != nil {
		return nil, err
	}
	changed := req.Metadata != nil || req.Tags != nil
	if changed && doc.Status == model.DocStatusProcessing {
		// In-flight ingestion already snapshotted the document and its
		// final upsert would overwrite this change with stale values.
		// Reject with 409; the client retries once the job finishes.
		// (pending is safe: the pipeline reads fresh values at job start.)
		return nil, model.Conflict("document is being processed, retry the update later")
	}
	err = s.deps.Store.UpdateDocument(ctx, docID, func(d *model.Document) {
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
	if !changed {
		return s.deps.Store.GetDocument(ctx, docID)
	}
	// Refresh the denormalized vector payload so tag/metadata filters
	// match the new values without re-embedding the document.
	doc, err = s.deps.Store.GetDocument(ctx, docID)
	if err != nil {
		return nil, mapStoreErr(err, "document")
	}
	meta := make(map[string]string, len(doc.Metadata))
	for k, v := range doc.Metadata {
		meta[k] = fmt.Sprint(v)
	}
	if err := s.deps.Vectors.UpdatePayload(ctx, datasetID, docID, doc.Tags, meta); err != nil {
		return nil, model.Internal(err)
	}
	return doc, nil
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
	if doc.Status == model.DocStatusProcessing {
		// An in-flight ingest commits chunks/vectors in batches and could
		// re-commit data for this document after we delete it, leaving
		// orphaned rows. Reject until the job finishes (same policy as
		// Update/replace/Reindex).
		return model.Conflict("document is being processed, retry the delete later")
	}
	// Fail fast on index cleanup so a backend failure leaves the
	// document intact and the client can retry the whole delete.
	if err := s.removeIndex(ctx, ds.ID, docID); err != nil {
		return err
	}
	if err := s.deps.Objects.Delete(doc.FilePath); err != nil {
		// The document row and index are already gone; a leftover raw
		// file is harmless and can be garbage-collected later.
		s.deps.Logger.Warn("delete object file", "path", doc.FilePath, "err", err)
	}
	if err := s.deps.Store.DeleteDocument(ctx, docID); err != nil {
		return mapStoreErr(err, "document")
	}
	return nil
}

// removeIndex deletes a document's vectors and chunk rows. Vector and
// chunk failures are returned so callers can fail fast; the object file
// is intentionally left to the caller.
func (s *DocumentService) removeIndex(ctx context.Context, datasetID, docID string) error {
	if err := s.deps.Vectors.DeleteByDocument(ctx, datasetID, docID); err != nil {
		return model.Internal(err)
	}
	if err := s.deps.Store.DeleteChunksByDocument(ctx, docID); err != nil {
		return model.Internal(err)
	}
	return nil
}

// BatchDeleteFailure records why one document could not be deleted.
type BatchDeleteFailure struct {
	DocumentID string `json:"document_id"`
	Reason     string `json:"reason"`
	Code       int    `json:"code"`
}

// BatchDeleteResult reports per-document outcomes of a batch delete.
type BatchDeleteResult struct {
	Deleted int                  `json:"deleted"`
	Failed  []BatchDeleteFailure `json:"failed"`
}

// BatchDelete removes multiple documents. It never aborts midway: every
// document is attempted and failures are collected in the result so the
// caller sees a partial-success report (missing documents count as
// already deleted).
func (s *DocumentService) BatchDelete(ctx context.Context, datasetID string, docIDs []string) (*BatchDeleteResult, error) {
	if _, err := s.deps.Store.GetDataset(ctx, datasetID); err != nil {
		return nil, mapStoreErr(err, "dataset")
	}
	result := &BatchDeleteResult{Failed: []BatchDeleteFailure{}}
	for _, id := range docIDs {
		err := s.Delete(ctx, datasetID, id)
		if err == nil {
			result.Deleted++
			continue
		}
		code := 500
		if appErr, ok := model.AsAppError(err); ok {
			code = appErr.Code
			if code == 404 {
				// Already gone: count as deleted, not a failure.
				result.Deleted++
				continue
			}
		}
		result.Failed = append(result.Failed, BatchDeleteFailure{
			DocumentID: id, Reason: err.Error(), Code: code,
		})
	}
	return result, nil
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
	if doc.Status == model.DocStatusProcessing {
		// A job for this document is already running; enqueuing another
		// one would only duplicate the work (and race on the payload).
		return nil, model.Conflict("document is being processed, no need to reindex yet")
	}
	if err := s.deps.Pipeline.Submit(ctx, docID); err != nil {
		return nil, model.Internal(err)
	}
	s.setStatus(ctx, docID, model.DocStatusPending, "queued for reindex")
	return &ReindexResult{Message: "document queued for reindex", DocumentID: doc.ID}, nil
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
