package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Arvintian/sift/internal/model"
)

func init() { gin.SetMode(gin.TestMode) }

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestAuthMiddleware(t *testing.T) {
	engine := gin.New()
	v1 := engine.Group("/api/v1", authMiddleware("secret"))
	v1.GET("/ping", func(c *gin.Context) { writeJSON(c, http.StatusOK, "pong") })

	cases := []struct {
		name   string
		header string
		status int
	}{
		{"no header", "", http.StatusUnauthorized},
		{"wrong scheme", "Basic secret", http.StatusUnauthorized},
		{"wrong token", "Bearer wrong", http.StatusUnauthorized},
		{"valid token", "Bearer secret", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tc.status, w.Body.String())
			}
		})
	}
}

func TestAuthMiddlewareDisabledWithEmptyToken(t *testing.T) {
	engine := gin.New()
	v1 := engine.Group("/api/v1", authMiddleware(""))
	v1.GET("/ping", func(c *gin.Context) { writeJSON(c, http.StatusOK, "pong") })

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("empty token should disable auth, got %d", w.Code)
	}
}

func TestWriteJSONEnvelope(t *testing.T) {
	engine := gin.New()
	engine.GET("/ok", func(c *gin.Context) {
		writeJSON(c, http.StatusCreated, map[string]string{"a": "b"})
	})
	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("status = %d", w.Code)
	}
	var resp apiResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Success || resp.Message != "ok" {
		t.Errorf("envelope: %+v", resp)
	}
	data, _ := json.Marshal(resp.Data)
	if string(data) != `{"a":"b"}` {
		t.Errorf("data: %s", data)
	}
}

func TestWriteErrorMapsAppError(t *testing.T) {
	engine := gin.New()
	engine.GET("/boom", func(c *gin.Context) {
		writeError(c, testLogger(), model.NotFound("nope"))
	})
	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
	var resp apiResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Success || resp.Message != "nope" {
		t.Errorf("envelope: %+v", resp)
	}
}

func TestWriteErrorHidesInternal(t *testing.T) {
	engine := gin.New()
	engine.GET("/boom", func(c *gin.Context) {
		writeError(c, testLogger(), errors.New("db password leaked"))
	})
	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d", w.Code)
	}
	var resp apiResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Message != "internal error" {
		t.Errorf("internal error should be masked, got %q", resp.Message)
	}
}

func TestRecoverMiddleware(t *testing.T) {
	engine := gin.New()
	engine.Use(recoverMiddleware(testLogger()))
	engine.GET("/panic", func(c *gin.Context) { panic("kaboom") })

	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req) // must not propagate the panic

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", w.Code)
	}
	var resp apiResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Success {
		t.Error("panic should produce an error envelope")
	}
}
