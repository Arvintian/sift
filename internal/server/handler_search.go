package server

import (
	"encoding/json"
	"fmt"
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
	Query               string              `json:"query"`
	DatasetID           string              `json:"dataset_id"`
	TopK                int                 `json:"top_k"`
	RetrievalMode       string              `json:"retrieval_mode"`
	Stream              bool                `json:"stream"`
	SimilarityThreshold float64             `json:"similarity_threshold"`
	ChatHistory         []model.ChatMessage `json:"chat_history"`
}

func (h *handlers) ask(c *gin.Context) {
	var req qaReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	sreq := &service.QARequest{
		Query: req.Query, DatasetID: req.DatasetID, TopK: req.TopK,
		RetrievalMode: req.RetrievalMode, Stream: req.Stream,
		SimilarityThreshold: req.SimilarityThreshold,
		ChatHistory:         req.ChatHistory,
	}
	if req.Stream {
		h.askStream(c, sreq)
		return
	}
	resp, err := h.services.QA.Ask(c.Request.Context(), sreq)
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, resp)
}

// askStream answers over server-sent events. Each answer chunk is emitted
// as a "delta" event and each thinking chunk as a "reasoning" event; a
// final "done" event carries the full response (answer + reasoning +
// cited context). Failures before the first event are reported as a single
// "error" event because headers are already sent.
func (h *handlers) askStream(c *gin.Context, req *service.QARequest) {
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.WriteHeader(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	send := func(event string, v any) {
		data, _ := json.Marshal(v)
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, data)
		if flusher != nil {
			flusher.Flush()
		}
	}

	resp, err := h.services.QA.AskStream(c.Request.Context(), req,
		func(delta string) { send("delta", map[string]string{"delta": delta}) },
		func(reasoning string) { send("reasoning", map[string]string{"delta": reasoning}) },
	)
	if err != nil {
		send("error", map[string]string{"message": err.Error()})
		return
	}
	send("done", resp)
}
