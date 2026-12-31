package server

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/service"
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
		DatasetID:  datasetID,
		DocumentID: form.Get("document_id"),
		FileName:   header.Filename,
		Content:    content,
		Title:      form.Get("title"),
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

func (h *handlers) getDocumentRaw(c *gin.Context) {
	content, doc, err := h.services.Documents.Raw(c.Request.Context(), c.Param("id"), c.Param("docId"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	c.Data(http.StatusOK, contentTypeForName(doc.Filename), content)
}

// extraContentTypes covers extensions Go's mime table lacks (notably .md);
// all entries are text and get an explicit utf-8 charset.
var extraContentTypes = map[string]string{
	".md":       "text/markdown; charset=utf-8",
	".markdown": "text/markdown; charset=utf-8",
	".mmd":      "text/plain; charset=utf-8",
	".yaml":     "text/yaml; charset=utf-8",
	".yml":      "text/yaml; charset=utf-8",
	".tsx":      "text/plain; charset=utf-8",
	".ts":       "text/plain; charset=utf-8",
	".go":       "text/plain; charset=utf-8",
	".py":       "text/plain; charset=utf-8",
	".java":     "text/plain; charset=utf-8",
	".sh":       "text/plain; charset=utf-8",
	".ini":      "text/plain; charset=utf-8",
	".conf":     "text/plain; charset=utf-8",
}

// contentTypeForName guesses a displayable content type from the filename
// extension; text types get an explicit utf-8 charset so browsers render
// Chinese markdown/plain text correctly.
func contentTypeForName(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := extraContentTypes[ext]; ok {
		return ct
	}
	ct := mime.TypeByExtension(ext)
	if ct == "" {
		return "application/octet-stream"
	}
	switch {
	case strings.HasPrefix(ct, "text/"):
		return ct + "; charset=utf-8"
	case ct == "application/json", ct == "application/xml",
		ct == "application/javascript", ct == "application/x-yaml":
		return ct + "; charset=utf-8"
	}
	return ct
}

func (h *handlers) listDocumentChunks(c *gin.Context) {
	chunks, err := h.services.Documents.Chunks(c.Request.Context(), c.Param("id"), c.Param("docId"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"chunks": chunks, "total": len(chunks)})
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
	res, err := h.services.Documents.BatchDelete(c.Request.Context(), c.Param("id"), req.DocumentIDs)
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}

func (h *handlers) reindexDocument(c *gin.Context) {
	res, err := h.services.Documents.Reindex(c.Request.Context(), c.Param("id"), c.Param("docId"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}
