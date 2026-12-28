package server

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/service"
)

// handlers carries the shared dependencies for all route handlers.
type handlers struct {
	services *service.Services
	logger   *slog.Logger
}

// ---------------------------------------------------------------------------
// health
// ---------------------------------------------------------------------------

func (h *handlers) health(c *gin.Context) {
	writeJSON(c, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "sift",
	})
}
