package httpapi

import (
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
)

// Light payloads for budget phones on patchy data (roadmap item 16): the big
// JSON reads reps make are gzip-compressed when the client accepts it. Mobile
// HTTP clients decompress transparently. Typically 5-10x smaller.
var gzipPaths = []string{"/v1/sync/bootstrap", "/v1/plan", "/v1/items", "/v1/parties", "/v1/vouchers"}

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed); return w }}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) { return g.gz.Write(b) }

func (g *gzipResponseWriter) WriteHeader(code int) {
	g.Header().Del("Content-Length")
	g.ResponseWriter.WriteHeader(code)
}

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || !compressible(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		gz := gzPool.Get().(*gzip.Writer)
		gz.Reset(w)
		defer func() {
			_ = gz.Close()
			gzPool.Put(gz)
		}()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, gz: gz}, r)
	})
}

func compressible(path string) bool {
	for _, p := range gzipPaths {
		if path == p || (strings.HasPrefix(path, p+"/") && !strings.HasSuffix(path, ".csv") && !strings.Contains(path, "/export")) {
			return true
		}
	}
	return false
}
