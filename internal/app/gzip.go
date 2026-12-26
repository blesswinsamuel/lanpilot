package app

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
	"github.com/blesswinsamuel/lanpilot/internal/web"
)

const rpcGzipMinBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

func appendVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, tok := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

type gzipResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
	decided     bool
	compressing bool
	buf         []byte
	gzw         *gzip.Writer
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.statusCode = code
	g.wroteHeader = true
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.statusCode = http.StatusOK
		g.wroteHeader = true
	}
	if g.decided {
		if g.compressing {
			return g.gzw.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	if g.statusCode == http.StatusNoContent || g.statusCode == http.StatusNotModified || g.ResponseWriter.Header().Get("Content-Encoding") != "" {
		g.decided = true
		g.ResponseWriter.WriteHeader(g.statusCode)
		return g.ResponseWriter.Write(p)
	}
	g.buf = append(g.buf, p...)
	if len(g.buf) < rpcGzipMinBytes {
		return len(p), nil
	}
	g.decided = true
	g.compressing = true
	h := g.ResponseWriter.Header()
	if h.Get("Content-Type") == "" && len(g.buf) > 0 {
		h.Set("Content-Type", http.DetectContentType(g.buf))
	}
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	appendVaryHeader(h, "Accept-Encoding")
	g.ResponseWriter.WriteHeader(g.statusCode)
	gzw := gzipWriterPool.Get().(*gzip.Writer)
	gzw.Reset(g.ResponseWriter)
	g.gzw = gzw
	if _, err := g.gzw.Write(g.buf); err != nil {
		return 0, err
	}
	g.buf = nil
	return len(p), nil
}

func (g *gzipResponseWriter) Flush() {
	if g.compressing && g.gzw != nil {
		_ = g.gzw.Flush()
	} else if !g.decided && g.wroteHeader {
		g.decided = true
		g.ResponseWriter.WriteHeader(g.statusCode)
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	}
	if fl, ok := g.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (g *gzipResponseWriter) finish() {
	if g.compressing && g.gzw != nil {
		_ = g.gzw.Close()
		g.gzw.Reset(io.Discard)
		gzipWriterPool.Put(g.gzw)
		g.gzw = nil
		return
	}
	if !g.decided && g.wroteHeader {
		if len(g.buf) > 0 {
			appendVaryHeader(g.ResponseWriter.Header(), "Accept-Encoding")
		}
		g.ResponseWriter.WriteHeader(g.statusCode)
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	}
}

// gzipMiddleware compresses unary RPC responses >= rpcGzipMinBytes while bypassing server streams.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == lanpilotv1connect.LanpilotServiceStreamLiveStatsProcedure ||
			r.URL.Path == lanpilotv1connect.LanpilotServiceStreamEventsProcedure ||
			!web.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}
