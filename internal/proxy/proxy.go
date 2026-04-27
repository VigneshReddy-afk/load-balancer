// Package proxy implements the core reverse-proxy handler for Tiding.
//
// Key features added in this version:
//   - Automatic retry (up to maxRetries) when a backend has a transport error.
//     Each failed backend is immediately marked unhealthy so the retry picks
//     a different one.  The circuit breaker is consulted before each attempt.
//   - Circuit-breaker integration: RecordSuccess / RecordFailure are called
//     on every completed request so the CB can open/close automatically.
//   - Prometheus instrumentation: requests_total, request_duration_seconds,
//     active_connections, retries_total are updated on every request.
package proxy

import (
	"log/slog"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	met "github.com/tiding/tiding/internal/metrics"

	"github.com/tiding/tiding/internal/balancer"
)

const maxRetries = 2 // total attempts = 1 original + 2 retries

// Proxy is an http.Handler that forwards requests to a healthy backend.
type Proxy struct {
	manager   *balancer.Manager
	transport http.RoundTripper
}

// New creates a Proxy backed by the given balancer Manager.
func New(manager *balancer.Manager) *Proxy {
	transport := &http.Transport{
		MaxIdleConns:        200,
		MaxIdleConnsPerHost: 50,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   false, // WebSocket needs HTTP/1.1
	}
	return &Proxy{manager: manager, transport: transport}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	clientIP := extractIP(r)

	// ── WebSocket: bypass ReverseProxy entirely ───────────────────────────────
	if isWebSocketUpgrade(r) {
		backend := p.manager.Next(clientIP)
		if backend == nil {
			http.Error(w, "503 Service Unavailable — no healthy backends", http.StatusServiceUnavailable)
			return
		}
		slog.Info("websocket upgrade", "path", r.URL.Path, "backend", backend.URL.Host)
		backend.ActiveConns.Add(1)
		backend.TotalConns.Add(1)
		met.ActiveConnections.WithLabelValues(backend.URL.Host).Inc()
		defer func() {
			backend.ActiveConns.Add(-1)
			met.ActiveConnections.WithLabelValues(backend.URL.Host).Dec()
		}()
		proxyWebSocket(w, r, backend.URL.String())
		return
	}

	// ── HTTP: try up to (1 + maxRetries) backends ────────────────────────────
	for attempt := 0; attempt <= maxRetries; attempt++ {
		backend := p.manager.Next(clientIP)
		if backend == nil {
			http.Error(w, "503 Service Unavailable — no healthy backends", http.StatusServiceUnavailable)
			return
		}

		// Circuit breaker check — skip this backend if its breaker is open.
		// The backend is already marked unhealthy when the CB opened, so
		// manager.Next() normally won't reach here. This guard handles the
		// rare race where CB opened but SetHealthy hasn't propagated yet.
		if !backend.CB.Allow() {
			met.CircuitBreakerOpen.WithLabelValues(backend.URL.Host).Set(1)
			slog.Warn("circuit open, skipping backend",
				"backend", backend.URL.Host, "attempt", attempt+1)
			continue
		}

		// Track active connections.
		backend.ActiveConns.Add(1)
		backend.TotalConns.Add(1)
		met.ActiveConnections.WithLabelValues(backend.URL.Host).Inc()
		start := time.Now()

		// failed is set to true inside ErrorHandler (transport-level failure).
		// We use it to decide whether to retry after ServeHTTP returns.
		var failed bool
		isFinalAttempt := attempt == maxRetries

		rev := &httputil.ReverseProxy{
			Director: func(req *http.Request) {
				req.URL.Scheme = backend.URL.Scheme
				req.URL.Host = backend.URL.Host
				req.Host = backend.URL.Host
				req.Header.Set("X-Forwarded-For", clientIP)
				req.Header.Set("X-Forwarded-Host", r.Host)
				req.Header.Set("X-Forwarded-Proto", scheme(r))
				req.Header.Set("X-Real-IP", clientIP)
			},
			Transport: p.transport,

			// ModifyResponse is called on every successful HTTP response from backend.
			ModifyResponse: func(resp *http.Response) error {
				dur := time.Since(start)
				backend.ActiveConns.Add(-1)
				met.ActiveConnections.WithLabelValues(backend.URL.Host).Dec()
				backend.RecordLatency(dur)
				backend.CB.RecordSuccess()
				met.CircuitBreakerOpen.WithLabelValues(backend.URL.Host).Set(0)

				// Prometheus: record request outcome.
				met.RequestsTotal.WithLabelValues(
					r.Method,
					strconv.Itoa(resp.StatusCode),
					backend.URL.Host,
				).Inc()
				met.RequestDuration.WithLabelValues(r.Method, backend.URL.Host).Observe(dur.Seconds())

				resp.Header.Set("X-Served-By", "tiding")
				resp.Header.Set("X-Backend", backend.URL.Host)
				return nil
			},

			// ErrorHandler is called only on transport-level errors (connection
			// refused, timeout, etc.) — i.e. BEFORE any bytes are written to the
			// client. That means we can safely retry without buffering.
			ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
				dur := time.Since(start)
				backend.ActiveConns.Add(-1)
				met.ActiveConnections.WithLabelValues(backend.URL.Host).Dec()
				backend.RecordLatency(dur)
				backend.CB.RecordFailure()

				// KEY DESIGN: only mark the backend unhealthy when the circuit
				// breaker OPENS (after maxFailures errors). For the first few
				// failures the backend stays in the pool so every retry attempt
				// counts as a real failure towards the CB threshold.
				// Without this, SetHealthy(false) on failure #1 means manager.Next()
				// returns nil for all retries — CB never accumulates 5 failures.
				if backend.CB.IsOpen() {
					met.CircuitBreakerOpen.WithLabelValues(backend.URL.Host).Set(1)
					backend.SetHealthy(false)
					slog.Warn("circuit breaker opened — backend removed from pool",
						"backend", backend.URL.Host)
				}

				failed = true

				slog.Error("proxy error",
					"backend", backend.URL.Host,
					"attempt", attempt+1,
					"err", err,
				)

				if isFinalAttempt {
					// All retries exhausted — return 502 to the client.
					met.RequestsTotal.WithLabelValues(r.Method, "502", backend.URL.Host).Inc()
					http.Error(rw, "502 Bad Gateway — all retries exhausted", http.StatusBadGateway)
				} else {
					// Don't write anything — the outer loop will retry with a new backend.
					met.RetriesTotal.WithLabelValues(backend.URL.Host).Inc()
					slog.Info("retrying request",
						"failed_backend", backend.URL.Host,
						"attempt", attempt+1,
						"max", maxRetries+1,
					)
				}
			},
		}

		rev.ServeHTTP(w, r)

		if !failed {
			return // success — done
		}
		// loop continues: if CB opened, backend is now unhealthy and Next() skips it.
		// If CB not yet open, backend is still healthy — Next() may return it again
		// for another attempt, which is intentional: each attempt is another failure
		// recorded against the CB threshold.
	}

	// Reached only when every attempt hit a circuit-open backend (ErrorHandler
	// was never invoked so nothing was written above). Return 503.
	http.Error(w, "503 Service Unavailable — all backends circuit-open", http.StatusServiceUnavailable)
}

// extractIP returns the real client IP, respecting X-Forwarded-For.
func extractIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.Index(xff, ","); idx != -1 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	addr := r.RemoteAddr
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[:i]
		}
	}
	return addr
}

func scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}
