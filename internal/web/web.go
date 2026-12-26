package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

type cachedAsset struct {
	raw         []byte
	gz          []byte
	contentType string
	etag        string
	isAsset     bool
}

func isCompressibleExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".js", ".mjs", ".css", ".svg", ".json", ".txt", ".xml":
		return true
	default:
		return false
	}
}

func contentTypeForPath(p string) string {
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func gzipBytes(raw []byte) []byte {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil
	}
	if err := zw.Close(); err != nil {
		return nil
	}
	if buf.Len() >= len(raw) {
		return nil
	}
	return buf.Bytes()
}

// AcceptsGzip reports whether the Accept-Encoding header permits gzip.
func AcceptsGzip(header string) bool {
	return acceptsGzip(header)
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		name, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		if hasParams {
			for _, p := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
						return false
					}
				}
			}
		}
		return true
	}
	return false
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		c := strings.TrimSpace(candidate)
		if c == "*" || c == etag || strings.TrimPrefix(c, "W/") == etag {
			return true
		}
	}
	return false
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
}

func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			setSecurityHeaders(w)
			http.Error(w, "Web UI not built", http.StatusNotFound)
		})
	}
	return newHandler(sub)
}

func newHandler(sub fs.FS) http.Handler {
	assets := make(map[string]cachedAsset)
	_ = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		raw, readErr := fs.ReadFile(sub, p)
		if readErr != nil {
			return nil
		}
		sum := sha256.Sum256(raw)
		var gz []byte
		if isCompressibleExt(path.Ext(p)) {
			gz = gzipBytes(raw)
		}
		assets[p] = cachedAsset{
			raw:         raw,
			gz:          gz,
			contentType: contentTypeForPath(p),
			etag:        `"` + hex.EncodeToString(sum[:8]) + `"`,
			isAsset:     strings.HasPrefix(p, "assets/"),
		}
		return nil
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if reqPath == "" {
			reqPath = "index.html"
		}

		asset, found := assets[reqPath]
		if !found {
			// Don't serve index.html for missing static assets.
			if strings.HasPrefix(reqPath, "assets/") {
				http.NotFound(w, r)
				return
			}
			asset, found = assets["index.html"]
			if !found {
				http.Error(w, "index.html not found", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
		} else if asset.isAsset {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else if reqPath == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}

		w.Header().Set("Content-Type", asset.contentType)
		w.Header().Set("ETag", asset.etag)
		if len(asset.gz) > 0 {
			w.Header().Add("Vary", "Accept-Encoding")
		}

		if etagMatches(r.Header.Get("If-None-Match"), asset.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		body := asset.raw
		if len(asset.gz) > 0 && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			w.Header().Set("Content-Encoding", "gzip")
			body = asset.gz
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))

		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(body)
	})
}
