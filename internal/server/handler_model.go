package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
	"github.com/Arvintian/sift/internal/service"
)

// ---------------------------------------------------------------------------
// model handlers
// ---------------------------------------------------------------------------

type createModelReq struct {
	Name         string                  `json:"name"`
	Description  string                  `json:"description"`
	ModelType    string                  `json:"model_type"`
	Provider     string                  `json:"provider"`
	ModelName    string                  `json:"model_name"`
	Config       model.AIModelConfig     `json:"config"`
	Capabilities model.ModelCapabilities `json:"capabilities"`
	IsDefault    bool                    `json:"is_default"`
}

func (h *handlers) createModel(c *gin.Context) {
	var req createModelReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	m, err := h.services.Models.Create(c.Request.Context(), &service.CreateRequest{
		Name: req.Name, Description: req.Description,
		ModelType: req.ModelType, Provider: req.Provider, ModelName: req.ModelName,
		Config: req.Config, Capabilities: req.Capabilities, IsDefault: req.IsDefault,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusCreated, m)
}

func (h *handlers) listModels(c *gin.Context) {
	list, err := h.services.Models.List(c.Request.Context(),
		c.Query("model_type"), c.Query("provider"), c.Query("status"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"models": list, "total": len(list)})
}

func (h *handlers) getModel(c *gin.Context) {
	m, err := h.services.Models.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, m)
}

type updateModelReq struct {
	Name         *string                  `json:"name"`
	Description  *string                  `json:"description"`
	Provider     *string                  `json:"provider"`
	ModelName    *string                  `json:"model_name"`
	Config       *model.AIModelConfig     `json:"config"`
	Capabilities *model.ModelCapabilities `json:"capabilities"`
	Status       *string                  `json:"status"`
	IsDefault    *bool                    `json:"is_default"`
	IsActive     *bool                    `json:"is_active"`
}

func (h *handlers) updateModel(c *gin.Context) {
	var req updateModelReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	m, err := h.services.Models.Update(c.Request.Context(), c.Param("id"), &service.UpdateRequest{
		Name: req.Name, Description: req.Description, Provider: req.Provider,
		ModelName: req.ModelName, Config: req.Config, Capabilities: req.Capabilities,
		Status: req.Status, IsDefault: req.IsDefault, IsActive: req.IsActive,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, m)
}

func (h *handlers) deleteModel(c *gin.Context) {
	if err := h.services.Models.Delete(c.Request.Context(), c.Param("id")); err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"deleted": true})
}

type checkModelReq struct {
	ModelType string              `json:"model_type"`
	ModelName string              `json:"model_name"`
	Config    model.AIModelConfig `json:"config"`
}

func (h *handlers) checkModel(c *gin.Context) {
	var req checkModelReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	res, err := h.services.Models.Check(c.Request.Context(), &service.CheckRequest{
		ModelType: req.ModelType, ModelName: req.ModelName, Config: req.Config,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}

type upsertModelReq struct {
	Name         string                  `json:"name"`
	Description  string                  `json:"description"`
	ModelType    string                  `json:"model_type"`
	Provider     string                  `json:"provider"`
	ModelName    string                  `json:"model_name"`
	Config       model.AIModelConfig     `json:"config"`
	Capabilities model.ModelCapabilities `json:"capabilities"`
	IsDefault    bool                    `json:"is_default"`
	IsActive     bool                    `json:"is_active"`
}

func (h *handlers) upsertModel(c *gin.Context) {
	var req upsertModelReq
	if err := bindJSON(c, &req); err != nil {
		writeError(c, h.logger, model.BadRequest("invalid request body: %v", err))
		return
	}
	res, err := h.services.Models.Upsert(c.Request.Context(), &service.UpsertRequest{
		Name: req.Name, Description: req.Description,
		ModelType: req.ModelType, Provider: req.Provider, ModelName: req.ModelName,
		Config: req.Config, Capabilities: req.Capabilities, IsDefault: req.IsDefault,
	})
	if err != nil {
		writeError(c, h.logger, err)
		return
	}
	writeJSON(c, http.StatusOK, res)
}
