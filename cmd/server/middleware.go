package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

func shouldSkipGzip(r *http.Request) bool {
	if r.Method == http.MethodHead {
		return true
	}
	p := r.URL.Path
	if p == "/tasks/events" || p == "/tasks/export" || strings.HasPrefix(p, "/attachments/") {
		return true
	}
	return false
}

// gzipMiddleware nén nhanh (gzip.BestSpeed) các phản hồi văn bản (HTML, CSS, JS)
// khi trình duyệt hỗ trợ Accept-Encoding: gzip; tự bỏ qua SSE và tệp nhị phân đã nén (.xlsx, ảnh, PDF).
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shouldSkipGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}

		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compress    bool
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true

	// Không nén phản hồi không có thân (1xx, 204), chuyển hướng (3xx) hoặc đã có Content-Encoding sẵn.
	if status >= 200 && status != http.StatusNoContent && (status < 300 || status >= 400) && g.Header().Get("Content-Encoding") == "" {
		g.compress = true
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		g.WriteHeader(http.StatusOK)
	}
	if !g.compress {
		return g.ResponseWriter.Write(p)
	}
	if g.gz == nil {
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(g.ResponseWriter)
		g.gz = gz
	}
	return g.gz.Write(p)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

// serverTimingMiddleware gắn header Server-Timing (chỉ chứa thời gian xử lý ms, không lộ dữ liệu nhạy cảm)
// giúp đo trực tiếp độ trễ server trong Chrome DevTools -> Network -> Timing.
func serverTimingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks/events" {
			next.ServeHTTP(w, r)
			return
		}
		tw := &timingResponseWriter{
			ResponseWriter: w,
			start:          time.Now(),
		}
		next.ServeHTTP(tw, r)
	})
}

type timingResponseWriter struct {
	http.ResponseWriter
	start       time.Time
	wroteHeader bool
}

func (t *timingResponseWriter) Unwrap() http.ResponseWriter {
	return t.ResponseWriter
}

func (t *timingResponseWriter) WriteHeader(status int) {
	if !t.wroteHeader {
		t.wroteHeader = true
		durMs := float64(time.Since(t.start).Microseconds()) / 1000.0
		t.Header().Set("Server-Timing", fmt.Sprintf("app;dur=%.1f", durMs))
	}
	t.ResponseWriter.WriteHeader(status)
}

func (t *timingResponseWriter) Write(p []byte) (int, error) {
	if !t.wroteHeader {
		t.WriteHeader(http.StatusOK)
	}
	return t.ResponseWriter.Write(p)
}
