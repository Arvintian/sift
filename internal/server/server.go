// Package server wires HTTP routes to services using gin.
package server

import (
	"log/slog"
	"net/http"
	"strconv"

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

// Shutdown gracefully stops the server.
func (s *Server) Shutdown() error {
	return s.http.Close()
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
		v1.PATCH("/datasets/:id/documents/:docId", h.updateDocument)
		v1.DELETE("/datasets/:id/documents/:docId", h.deleteDocument)
		v1.POST("/datasets/:id/documents/:docId/reindex", h.reindexDocument)

		// retrieval / generation
		v1.POST("/search", h.search)
		v1.POST("/qa", h.ask)
		v1.POST("/generate", h.generate)
	}
}
