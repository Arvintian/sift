package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/service"
)

// ---------------------------------------------------------------------------
// search / qa / generate handlers
// ---------------------------------------------------------------------------

type searchReq struct {
	Query               string              `json:"query"`
	DatasetID           string              `json:"dataset_id"`
	TopK                int                 `json:"top_k"`
	RetrievalMode       string              `json:"retrieval_mode"`
	SimilarityThreshold float64             `json:"similarity_threshold"`
	Metadata            map[string]any      `json:"metadata"`
	Tags                []string            `json:"tags"`
	ChatHistory         []model.ChatMessage `json:"chat_history"`
	MaxChunksPerDoc     int                 `json:"max_chunks_per_doc"`
}

func (h *handlers) search(c *gin.Context) {
	var req searchReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	resp, err := h.services.Search.Retrieve(c.Request.Context(), &service.SearchRequest{
		Query: req.Query, DatasetID: req.DatasetID, TopK: req.TopK,
		RetrievalMode: req.RetrievalMode, SimilarityThreshold: req.SimilarityThreshold,
		Metadata: req.Metadata, Tags: req.Tags, ChatHistory: req.ChatHistory,
		MaxChunksPerDoc: req.MaxChunksPerDoc,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, resp)
}

type qaReq struct {
	Query               string  `json:"query"`
	DatasetID           string  `json:"dataset_id"`
	TopK                int     `json:"top_k"`
	RetrievalMode       string  `json:"retrieval_mode"`
	Stream              bool    `json:"stream"`
	SimilarityThreshold float64 `json:"similarity_threshold"`
}

func (h *handlers) ask(c *gin.Context) {
	var req qaReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	resp, err := h.services.QA.Ask(c.Request.Context(), &service.QARequest{
		Query: req.Query, DatasetID: req.DatasetID, TopK: req.TopK,
		RetrievalMode: req.RetrievalMode, Stream: req.Stream,
		SimilarityThreshold: req.SimilarityThreshold,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, resp)
}

type generateReq struct {
	Query     string `json:"query"`
	Context   string `json:"context"`
	DatasetID string `json:"dataset_id"`
}

func (h *handlers) generate(c *gin.Context) {
	var req generateReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	resp, err := h.services.Generate.Generate(c.Request.Context(), &service.GenerateRequest{
		Query: req.Query, Context: req.Context, DatasetID: req.DatasetID,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, resp)
}
