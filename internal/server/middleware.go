package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
)

// authMiddleware enforces Bearer token authentication on /api/v1 routes.
// It is registered on the /api/v1 group so /health stays public.
func authMiddleware(token string) gin.HandlerFunc {
	// Precomputed once: comparing fixed-length digests with
	// subtle.ConstantTimeCompare avoids leaking the token through
	// response-time differences.
	tokenSum := sha256.Sum256([]byte(token))
	return func(c *gin.Context) {
		if token == "" {
			c.Next()
			return
		}
		const prefix = "Bearer "
		h := c.GetHeader("Authorization")
		if !strings.HasPrefix(h, prefix) {
			writeError(c, slog.Default(), model.Unauthorized("invalid or missing bearer token"))
			c.Abort()
			return
		}
		got := sha256.Sum256([]byte(strings.TrimPrefix(h, prefix)))
		if subtle.ConstantTimeCompare(got[:], tokenSum[:]) != 1 {
			writeError(c, slog.Default(), model.Unauthorized("invalid or missing bearer token"))
			c.Abort()
			return
		}
		c.Next()
	}
}

// loggingMiddleware logs each request with duration via slog.
func loggingMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		logger.Info("http",
			"method", c.Request.Method, "path", c.Request.URL.Path,
			"status", c.Writer.Status(), "duration_ms", time.Since(start).Milliseconds())
	}
}

// recoverMiddleware converts panics into 500 responses.
func recoverMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered", "panic", rec, "stack", string(debug.Stack()))
				writeError(c, logger, fmt.Errorf("panic: %v", rec))
				c.Abort()
			}
		}()
		c.Next()
	}
}
