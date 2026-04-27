// Package metrics registers all Prometheus metrics for Tiding.
// Import this package in any layer that needs to record data.
// The prometheus/promauto package registers metrics automatically on init.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// RequestsTotal counts every proxied HTTP request.
	// Labels: method (GET/POST/…), status (200/502/…), backend (host:port).
	RequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "tiding_requests_total",
		Help: "Total HTTP requests proxied by Tiding, labelled by method, status code, and backend.",
	}, []string{"method", "status", "backend"})

	// RequestDuration measures end-to-end proxy latency per request.
	// Labels: method, backend.
	RequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "tiding_request_duration_seconds",
		Help:    "End-to-end proxy request latency in seconds.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"method", "backend"})

	// BackendHealthy is 1 when the backend is healthy, 0 when unhealthy.
	BackendHealthy = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "tiding_backend_healthy",
		Help: "1 if the backend is reachable and healthy, 0 otherwise.",
	}, []string{"backend"})

	// ActiveConnections tracks in-flight requests per backend right now.
	ActiveConnections = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "tiding_active_connections",
		Help: "Number of currently in-flight requests per backend.",
	}, []string{"backend"})

	// CacheHitsTotal counts GET responses served from the in-memory cache.
	CacheHitsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "tiding_cache_hits_total",
		Help: "Total number of cache hits (responses served without hitting the backend).",
	})

	// CacheMissesTotal counts GET requests that had to go to the backend.
	CacheMissesTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "tiding_cache_misses_total",
		Help: "Total number of cache misses (requests forwarded to a backend).",
	})

	// CircuitBreakerOpen is 1 when the circuit breaker is open (rejecting traffic).
	CircuitBreakerOpen = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "tiding_circuit_breaker_open",
		Help: "1 if the circuit breaker is open for a backend (backend is being bypassed).",
	}, []string{"backend"})

	// RetriesTotal counts automatic retries after a backend transport error.
	RetriesTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "tiding_retries_total",
		Help: "Total automatic retries triggered by backend transport errors.",
	}, []string{"backend"})
)
