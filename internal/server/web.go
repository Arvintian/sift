package server

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// webFS holds the built single-page app (web/dist copied into webdist by
// `make web`). The placeholder file keeps the embed pattern valid before
// the UI is built.
//
//go:embed webdist
var webAssets embed.FS

var webDist fs.FS

func init() {
	sub, err := fs.Sub(webAssets, "webdist")
	if err != nil {
		panic(err)
	}
	webDist = sub
}

// serveWeb serves the embedded SPA. Unknown non-API paths fall back to
// index.html so client-side routing works on hard refresh.
func (s *Server) serveWeb(c *gin.Context) {
	reqPath := c.Request.URL.Path

	// API and health endpoints never fall through to the UI.
	if strings.HasPrefix(reqPath, "/api/") || reqPath == "/health" {
		c.JSON(http.StatusNotFound, apiResponse{Success: false, Message: "not found"})
		return
	}

	name := strings.TrimPrefix(path.Clean(reqPath), "/")
	if name == "." || name == "" {
		name = "index.html"
	}

	data, err := fs.ReadFile(webDist, name)
	if err != nil {
		// SPA fallback: let the frontend router handle unknown routes.
		data, err = fs.ReadFile(webDist, "index.html")
		if err != nil {
			c.String(http.StatusNotFound, "web UI not built (run `make web`)")
			return
		}
		name = "index.html"
	}

	// Fingerprinted assets are immutable; index.html must revalidate.
	if name == "index.html" {
		c.Header("Cache-Control", "no-cache")
	} else {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		c.Data(http.StatusOK, ct, data)
		return
	}
	c.Data(http.StatusOK, "application/octet-stream", data)
}
