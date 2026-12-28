package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/service"
)

// ---------------------------------------------------------------------------
// dataset handlers
// ---------------------------------------------------------------------------

type createDatasetReq struct {
	Name            string              `json:"name"`
	Description     string              `json:"description"`
	DenseModelID    *string             `json:"dense_model_id"`
	SparseModelID   *string             `json:"sparse_model_id"`
	AnalysisModelID *string             `json:"analysis_model_id"`
	RerankerModelID *string             `json:"reranker_model_id"`
	VisionModelID   *string             `json:"vision_model_id"`
	Config          model.DatasetConfig `json:"config"`
}

func (h *handlers) createDataset(c *gin.Context) {
	var req createDatasetReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	d, err := h.services.Datasets.Create(c.Request.Context(), &service.CreateDatasetRequest{
		Name: req.Name, Description: req.Description,
		DenseModelID: req.DenseModelID, SparseModelID: req.SparseModelID,
		AnalysisModelID: req.AnalysisModelID, RerankerModelID: req.RerankerModelID,
		VisionModelID: req.VisionModelID, Config: req.Config,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusCreated, d)
}

func (h *handlers) listDatasets(c *gin.Context) {
	list, err := h.services.Datasets.List(c.Request.Context(), c.Query("status"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{
		"datasets": list, "total": len(list), "page": 1, "page_size": len(list),
	})
}

func (h *handlers) getDataset(c *gin.Context) {
	d, err := h.services.Datasets.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, d)
}

type updateDatasetReq struct {
	Name            *string              `json:"name"`
	Description     *string              `json:"description"`
	DenseModelID    *string              `json:"dense_model_id"`
	SparseModelID   *string              `json:"sparse_model_id"`
	AnalysisModelID *string              `json:"analysis_model_id"`
	RerankerModelID *string              `json:"reranker_model_id"`
	VisionModelID   *string              `json:"vision_model_id"`
	Config          *model.DatasetConfig `json:"config"`
	Status          *string              `json:"status"`
}

func (h *handlers) updateDataset(c *gin.Context) {
	var req updateDatasetReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	d, err := h.services.Datasets.Update(c.Request.Context(), c.Param("id"), &service.UpdateDatasetRequest{
		Name: req.Name, Description: req.Description,
		DenseModelID: req.DenseModelID, SparseModelID: req.SparseModelID,
		AnalysisModelID: req.AnalysisModelID, RerankerModelID: req.RerankerModelID,
		VisionModelID: req.VisionModelID, Config: req.Config, Status: req.Status,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, d)
}

func (h *handlers) deleteDataset(c *gin.Context) {
	if err := h.services.Datasets.Delete(c.Request.Context(), c.Param("id")); err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"deleted": true})
}

func (h *handlers) datasetStats(c *gin.Context) {
	stats, err := h.services.Datasets.Stats(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, stats)
}
