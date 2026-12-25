package web

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerHeadersAndRouting(t *testing.T) {
	bigJS := strings.Repeat("console.log('hello world');", 100)
	fsys := fstest.MapFS{
		"index.html":          {Data: []byte("<html>ok</html>")},
		"assets/app-1.js":     {Data: []byte(bigJS)},
		"assets/font-1.woff2": {Data: []byte(strings.Repeat("WOFF2DATA", 50))},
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

	// Immutable asset caching (raw without Accept-Encoding)
	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil))
	if recAsset.Code != http.StatusOK {
		t.Fatalf("expected 200 for asset, got %d", recAsset.Code)
	}
	if recAsset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("unexpected asset cache header: %q", recAsset.Header().Get("Cache-Control"))
	}
	if recAsset.Header().Get("Content-Encoding") != "" {
		t.Errorf("expected raw response without Accept-Encoding: gzip")
	}
	etag := recAsset.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header")
	}

	// Conditional ETag -> 304
	req304 := httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Errorf("expected 304, got %d", rec304.Code)
	}

	// Gzipped asset when Accept-Encoding includes gzip
	reqGZ := httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil)
	reqGZ.Header.Set("Accept-Encoding", "gzip, deflate")
	recGZ := httptest.NewRecorder()
	h.ServeHTTP(recGZ, reqGZ)
	if recGZ.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip, got %q", recGZ.Header().Get("Content-Encoding"))
	}
	if recGZ.Body.Len() >= len(bigJS) {
		t.Errorf("expected compressed payload smaller than raw (%d >= %d)", recGZ.Body.Len(), len(bigJS))
	}
	zr, err := gzip.NewReader(recGZ.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	decoded, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || string(decoded) != bigJS {
		t.Fatalf("decoded gzip mismatch (err=%v)", err)
	}

	// .woff2 is never gzipped
	reqFont := httptest.NewRequest(http.MethodGet, "/assets/font-1.woff2", nil)
	reqFont.Header.Set("Accept-Encoding", "gzip")
	recFont := httptest.NewRecorder()
	h.ServeHTTP(recFont, reqFont)
	if recFont.Header().Get("Content-Encoding") != "" {
		t.Errorf("expected .woff2 served uncompressed, got %q", recFont.Header().Get("Content-Encoding"))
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
