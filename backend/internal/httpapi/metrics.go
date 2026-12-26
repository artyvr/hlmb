package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

var defaultDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

type histogram struct {
	buckets []int64
	sum     float64
	count   int64
}

type httpMetrics struct {
	mu       sync.Mutex
	requests map[string]int64 // key: method + "\x00" + code
	duration histogram
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{
		requests: make(map[string]int64),
		duration: histogram{buckets: make([]int64, len(defaultDurationBuckets))},
	}
}

func (m *httpMetrics) observe(method string, code int, seconds float64) {
	if m == nil {
		return
	}
	if code < 100 || code > 599 {
		code = http.StatusOK
	}
	allowedMethods := map[string]bool{
		"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true,
	}
	if !allowedMethods[method] {
		method = "OTHER"
	}
	m.mu.Lock()
	m.requests[fmt.Sprintf("%s\x00%d", method, code)]++
	m.duration.count++
	m.duration.sum += seconds
	for i, ub := range defaultDurationBuckets {
		if seconds <= ub {
			m.duration.buckets[i]++
		}
	}
	m.mu.Unlock()
}

func (s *Server) requestLoggerAndMetrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(ww, r)
		dur := time.Since(start).Seconds()
		s.metrics.observe(r.Method, ww.status, dur)
		if s.Logger != nil {
			s.Logger.Debug("http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.status,
				"duration_ms", int64(dur*1000),
				"request_id", w.Header().Get("X-Request-Id"),
			)
		}
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	if s.metrics == nil {
		s.metrics = newHTTPMetrics()
	}
	s.metrics.mu.Lock()
	reqs := make(map[string]int64, len(s.metrics.requests))
	for k, v := range s.metrics.requests {
		reqs[k] = v
	}
	d := histogram{
		buckets: append([]int64(nil), s.metrics.duration.buckets...),
		sum:     s.metrics.duration.sum,
		count:   s.metrics.duration.count,
	}
	s.metrics.mu.Unlock()

	var b strings.Builder
	writeMetric := func(name, mtype, help string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, mtype)
	}

	writeMetric("musicbox_http_requests_total", "counter", "Total HTTP requests by method and status code.")
	keys := make([]string, 0, len(reqs))
	for k := range reqs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts := strings.SplitN(k, "\x00", 2)
		fmt.Fprintf(&b, "musicbox_http_requests_total{method=%q,code=%q} %d\n", parts[0], parts[1], reqs[k])
	}

	writeMetric("musicbox_http_request_duration_seconds", "histogram", "HTTP request duration in seconds.")
	for i, ub := range defaultDurationBuckets {
		fmt.Fprintf(&b, "musicbox_http_request_duration_seconds_bucket{le=%q} %d\n", fmt.Sprintf("%g", ub), d.buckets[i])
	}
	fmt.Fprintf(&b, "musicbox_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", d.count)
	fmt.Fprintf(&b, "musicbox_http_request_duration_seconds_sum %g\n", d.sum)
	fmt.Fprintf(&b, "musicbox_http_request_duration_seconds_count %d\n", d.count)

	writeMetric("musicbox_active_streams", "gauge", "Currently active audio stream requests.")
	fmt.Fprintf(&b, "musicbox_active_streams %d\n", s.activeStreams.Load())

	writeMetric("musicbox_active_transcodes", "gauge", "Currently running FFmpeg transcode processes.")
	transcodes := 0
	if s.Transcoder != nil {
		transcodes = s.Transcoder.ActiveCount()
	}
	fmt.Fprintf(&b, "musicbox_active_transcodes %d\n", transcodes)

	writeMetric("musicbox_ws_clients", "gauge", "Connected WebSocket clients.")
	wsClients := 0
	if s.WS != nil {
		wsClients = s.WS.ClientCount()
	}
	fmt.Fprintf(&b, "musicbox_ws_clients %d\n", wsClients)

	writeMetric("musicbox_scan_running", "gauge", "Whether a library scan is currently running (0 or 1).")
	scanRunning := 0
	if s.ScanManager != nil && s.ScanManager.IsRunning() {
		scanRunning = 1
	}
	fmt.Fprintf(&b, "musicbox_scan_running %d\n", scanRunning)

	writeMetric("musicbox_db_pool_acquired_conns", "gauge", "Acquired connections in the PostgreSQL pool.")
	acquired, idle := 0, 0
	if s.Pool != nil && s.Pool.Stat() != nil {
		acquired = int(s.Pool.Stat().AcquiredConns())
		idle = int(s.Pool.Stat().IdleConns())
	}
	fmt.Fprintf(&b, "musicbox_db_pool_acquired_conns %d\n", acquired)

	writeMetric("musicbox_db_pool_idle_conns", "gauge", "Idle connections in the PostgreSQL pool.")
	fmt.Fprintf(&b, "musicbox_db_pool_idle_conns %d\n", idle)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
