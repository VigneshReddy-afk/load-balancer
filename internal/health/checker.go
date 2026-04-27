// Package health polls upstream backends and updates their health state.
// It also updates the Prometheus BackendHealthy gauge and calls
// the circuit breaker's RecordSuccess when a backend recovers.
package health

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/tiding/tiding/internal/balancer"
	met "github.com/tiding/tiding/internal/metrics"
)

// Checker periodically GETs a health-check path on each backend.
type Checker struct {
	backends []*balancer.Backend
	path     string
	interval time.Duration
	timeout  time.Duration
	client   *http.Client
}

// New creates a Checker. Call Run to start polling.
func New(backends []*balancer.Backend, path string, interval, timeout time.Duration) *Checker {
	return &Checker{
		backends: backends,
		path:     path,
		interval: interval,
		timeout:  timeout,
		client: &http.Client{
			Timeout: timeout,
			// A redirect itself counts as "reachable" — don't follow it.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Run starts the health-check loop. It blocks until ctx is cancelled.
func (c *Checker) Run(ctx context.Context) {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	// Initialise Prometheus gauges so Grafana sees them from the start.
	for _, b := range c.backends {
		host := b.URL.Host
		if b.IsHealthy() {
			met.BackendHealthy.WithLabelValues(host).Set(1)
		} else {
			met.BackendHealthy.WithLabelValues(host).Set(0)
		}
		if b.CB.IsOpen() {
			met.CircuitBreakerOpen.WithLabelValues(host).Set(1)
		} else {
			met.CircuitBreakerOpen.WithLabelValues(host).Set(0)
		}
	}

	// Immediate check before waiting for the first tick.
	c.checkAll(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.checkAll(ctx)
		}
	}
}

func (c *Checker) checkAll(ctx context.Context) {
	for _, b := range c.backends {
		ok := c.check(ctx, b)
		prev := b.IsHealthy()
		b.SetHealthy(ok)

		// Update Prometheus gauge.
		if ok {
			met.BackendHealthy.WithLabelValues(b.URL.Host).Set(1)
		} else {
			met.BackendHealthy.WithLabelValues(b.URL.Host).Set(0)
		}

		if prev != ok {
			if ok {
				slog.Info("backend recovered", "url", b.URL)
				// Health poll confirmed recovery — close the circuit breaker too.
				// This matters when the breaker is OPEN but the health check passes;
				// the proxy's RecordSuccess would never fire until traffic flows again.
				b.CB.RecordSuccess()
				met.CircuitBreakerOpen.WithLabelValues(b.URL.Host).Set(0)
			} else {
				slog.Warn("backend unhealthy", "url", b.URL)
			}
		}
	}
}

func (c *Checker) check(ctx context.Context, b *balancer.Backend) bool {
	target := fmt.Sprintf("%s://%s%s", b.URL.Scheme, b.URL.Host, c.path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "tiding-healthcheck/1.0")

	resp, err := c.client.Do(req)
	if err != nil {
		// Network error = server is unreachable (connection refused, timeout, etc.)
		return false
	}
	resp.Body.Close()
	// Any valid HTTP response means the server is alive.
	// We don't check status code here because the app's global error handler
	// may return 500 for paths that don't exist — that doesn't mean the
	// server is down. True "down" = no TCP connection at all.
	return true
}
