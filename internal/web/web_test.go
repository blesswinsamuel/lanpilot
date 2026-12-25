package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHandlerHeadersAndRouting(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":       {Data: []byte("<html>ok</html>")},
		"assets/app-1.js":  {Data: []byte("console.log(1)")},
	}
	h := newHandler(fsys)

	// SPA route fallback
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/devices/10.0.0.1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff header")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("missing X-Frame-Options header")
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("expected no-cache for SPA fallback, got %q", rec.Header().Get("Cache-Control"))
	}

	// HEAD returns no body
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/devices", nil))
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Errorf("expected empty 200 on HEAD, got %d len=%d", recHead.Code, recHead.Body.Len())
	}

	// Immutable asset caching
	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil))
	if recAsset.Code != http.StatusOK {
		t.Fatalf("expected 200 for asset, got %d", recAsset.Code)
	}
	if recAsset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("unexpected asset cache header: %q", recAsset.Header().Get("Cache-Control"))
	}

	// Missing asset returns 404 instead of index.html
	recMiss := httptest.NewRecorder()
	h.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if recMiss.Code != http.StatusNotFound {
		t.Errorf("expected 404 for missing asset, got %d", recMiss.Code)
	}

	// Non-GET/HEAD rejected
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/unknown", nil))
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405 for POST, got %d", recPost.Code)
	}
}
