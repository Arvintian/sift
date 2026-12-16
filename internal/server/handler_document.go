package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"sift/internal/model"
	"sift/internal/service"
)

// ---------------------------------------------------------------------------
// document handlers
// ---------------------------------------------------------------------------

func (h *handlers) uploadDocument(c *gin.Context) {
	datasetID := c.Param("id")
	if err := c.Request.ParseMultipartForm(service.MaxUploadSize); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid multipart form: %v", err))
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		writeError(c, h.logger, model.BadRequest("missing 'file' part"))
		return
	}
	defer file.Close()

	content, err := io.ReadAll(io.LimitReader(file, service.MaxUploadSize))
	if err != nil {
		writeError(c, h.logger, model.Internal(err))
		return
	}

	form := c.Request.PostForm
	req := &service.UploadRequest{
		DatasetID:       datasetID,
		DocumentID:      form.Get("document_id"),
		FileName:        header.Filename,
		Content:         content,
		Title:           form.Get("title"),
		ExtractKeywords: form.Get("extract_keywords") == "true",
		KeywordsOnly:    form.Get("keywords_only_mode") == "true",
	}
	if v := form.Get("tags"); v != "" {
		if err := json.Unmarshal([]byte(v), &req.Tags); err != nil {
			writeError(c, h.logger, model.BadRequest("tags must be a JSON array"))
			return
		}
	}
	if v := form.Get("metadata"); v != "" {
		if err := json.Unmarshal([]byte(v), &req.Metadata); err != nil {
			writeError(c, h.logger, model.BadRequest("metadata must be a JSON object"))
			return
		}
	}

	resp, err := h.services.Documents.Upload(c.Request.Context(), req)
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusCreated, resp)
}

func (h *handlers) listDocuments(c *gin.Context) {
	query := &service.ListQuery{DatasetID: c.Param("id")}
	if ids := c.Query("document_ids"); ids != "" {
		query.DocumentIDs = strings.Split(ids, ",")
	}
	query.Page, _ = strconv.Atoi(c.Query("page"))
	if v := c.Query("page_size"); v != "" {
		query.PageSize, _ = strconv.Atoi(v)
	} else {
		query.PageSize = 20
	}
	res, err := h.services.Documents.List(c.Request.Context(), query)
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}

func (h *handlers) getDocument(c *gin.Context) {
	doc, err := h.services.Documents.Get(c.Request.Context(), c.Param("id"), c.Param("docId"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, doc)
}

type updateDocumentReq struct {
	Metadata map[string]any `json:"metadata"`
	Tags     []string       `json:"tags"`
}

func (h *handlers) updateDocument(c *gin.Context) {
	var req updateDocumentReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	doc, err := h.services.Documents.Update(c.Request.Context(), c.Param("id"), c.Param("docId"),
		&service.UpdateDocRequest{Metadata: req.Metadata, Tags: req.Tags})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, doc)
}

func (h *handlers) deleteDocument(c *gin.Context) {
	if err := h.services.Documents.Delete(c.Request.Context(), c.Param("id"), c.Param("docId")); err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"deleted": true})
}

type batchDeleteReq struct {
	DocumentIDs []string `json:"document_ids"`
}

func (h *handlers) batchDeleteDocuments(c *gin.Context) {
	var req batchDeleteReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	if err := h.services.Documents.BatchDelete(c.Request.Context(), c.Param("id"), req.DocumentIDs); err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"deleted": len(req.DocumentIDs)})
}

func (h *handlers) reindexDocument(c *gin.Context) {
	res, err := h.services.Documents.Reindex(c.Request.Context(), c.Param("id"), c.Param("docId"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}
