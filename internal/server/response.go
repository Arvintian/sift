// Package server hosts the HTTP layer: gin router, middleware and handlers.
package server

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
)

// maxJSONBody limits request body size to 16 MiB.
const maxJSONBody = 16 << 20

// apiResponse is the unified JSON envelope for all API responses.
type apiResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// writeJSON writes a successful response envelope.
func writeJSON(c *gin.Context, status int, data any) {
	c.JSON(status, apiResponse{Success: true, Message: "ok", Data: data})
}

// writeError writes an error envelope. Non-AppError failures become 500.
func writeError(c *gin.Context, logger *slog.Logger, err error) {
	code := http.StatusInternalServerError
	msg := "internal error"
	if appErr, ok := model.AsAppError(err); ok {
		code, msg = appErr.Code, appErr.Error()
	} else {
		logger.Error("unhandled error", "err", err)
	}
	c.JSON(code, apiResponse{Success: false, Message: msg})
}

// bindJSON decodes the request body into dst with a 16 MiB cap.
func bindJSON(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBody)
	return c.ShouldBindJSON(dst)
}
