// Package server wires HTTP routes to services using gin.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/config"
	"github.com/Arvintian/sift/internal/service"
)

// Server owns the HTTP server and its dependencies.
type Server struct {
	cfg      *config.Config
	services *service.Services
	logger   *slog.Logger
	engine   *gin.Engine
	http     *http.Server
}

// New builds the server.
func New(cfg *config.Config, services *service.Services, logger *slog.Logger) *Server {
	if cfg.Server.Mode != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}

	s := &Server{cfg: cfg, services: services, logger: logger}
	engine := gin.New()
	engine.Use(recoverMiddleware(logger), loggingMiddleware(logger))
	s.registerRoutes(engine)

	port := cfg.Server.Port
	if port <= 0 {
		port = 8081
	}
	s.engine = engine
	s.http = &http.Server{
		Addr:         ":" + strconv.Itoa(port),
		Handler:      engine,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}
	return s
}

// Handler exposes the gin engine (useful for tests).
func (s *Server) Handler() http.Handler { return s.engine }

// Engine exposes the underlying gin engine (useful for tests).
func (s *Server) Engine() *gin.Engine { return s.engine }

// Run starts the HTTP server (blocking).
func (s *Server) Run() error {
	s.logger.Info("sift server listening", "addr", s.http.Addr, "mode", s.cfg.Server.Mode)
	err := s.http.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// shutdownTimeout bounds how long in-flight requests may finish during
// a graceful shutdown before the server is hard-closed.
const shutdownTimeout = 15 * time.Second

// Shutdown gracefully stops the server: listening sockets are closed
// immediately, in-flight requests get up to shutdownTimeout to finish,
// and only then are lingering connections force-closed.
func (s *Server) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		// Timeout expired: drop remaining connections.
		_ = s.http.Close()
		return err
	}
	return nil
}

func (s *Server) registerRoutes(engine *gin.Engine) {
	h := &handlers{services: s.services, logger: s.logger}

	// health (public - auth middleware only guards /api/v1)
	engine.GET("/health", h.health)

	v1 := engine.Group("/api/v1")
	v1.Use(authMiddleware(s.cfg.API.Token))
	{
		// models
		v1.POST("/models", h.createModel)
		v1.GET("/models", h.listModels)
		v1.POST("/models/check", h.checkModel)
		v1.POST("/models/upsert", h.upsertModel)

		v1.GET("/models/:id", h.getModel)
		v1.PUT("/models/:id", h.updateModel)
		v1.DELETE("/models/:id", h.deleteModel)

		// datasets
		v1.POST("/datasets", h.createDataset)
		v1.GET("/datasets", h.listDatasets)
		v1.GET("/datasets/:id", h.getDataset)
		v1.PUT("/datasets/:id", h.updateDataset)
		v1.DELETE("/datasets/:id", h.deleteDataset)
		v1.GET("/datasets/:id/stats", h.datasetStats)

		// documents
		v1.POST("/datasets/:id/documents", h.uploadDocument)
		v1.GET("/datasets/:id/documents", h.listDocuments)
		v1.POST("/datasets/:id/documents/batch-delete", h.batchDeleteDocuments)
		v1.GET("/datasets/:id/documents/:docId", h.getDocument)
		v1.GET("/datasets/:id/documents/:docId/chunks", h.listDocumentChunks)
		v1.GET("/datasets/:id/documents/:docId/raw", h.getDocumentRaw)
		v1.PATCH("/datasets/:id/documents/:docId", h.updateDocument)
		v1.DELETE("/datasets/:id/documents/:docId", h.deleteDocument)
		v1.POST("/datasets/:id/documents/:docId/reindex", h.reindexDocument)

		// retrieval / question answering
		v1.POST("/search", h.search)
		v1.POST("/qa", h.ask)
	}

	// Serve the embedded web UI; unknown non-API paths fall back to the SPA.
	engine.NoRoute(s.serveWeb)
}
