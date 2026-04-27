package balancer

import (
	"net/url"
	"sync/atomic"
	"time"

	"github.com/tiding/tiding/internal/circuitbreaker"
)

// Backend represents one upstream server in the pool.
type Backend struct {
	URL    *url.URL
	Weight int

	// CB is the per-backend circuit breaker.
	// It opens automatically after MaxFailures transport errors
	// and stays open for ResetTimeout before probing again.
	CB *circuitbreaker.Breaker

	healthy      atomic.Bool
	ActiveConns  atomic.Int64 // in-flight requests right now
	TotalConns   atomic.Int64 // all-time counter
	AvgLatencyNs atomic.Int64 // exponential moving average (nanoseconds)
}

// NewBackend parses rawURL and returns a healthy Backend with a circuit breaker
// configured for 5 failures within 10 s → open for 30 s.
func NewBackend(rawURL string, weight int) (*Backend, error) {
	return NewBackendWithCB(rawURL, weight, 5, 30*time.Second)
}

// NewBackendWithCB creates a Backend with a custom circuit-breaker threshold.
func NewBackendWithCB(rawURL string, weight, maxFailures int, resetTimeout time.Duration) (*Backend, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if weight <= 0 {
		weight = 1
	}
	b := &Backend{
		URL:    u,
		Weight: weight,
		CB:     circuitbreaker.New(maxFailures, resetTimeout),
	}
	b.healthy.Store(true)
	return b, nil
}

func (b *Backend) IsHealthy() bool    { return b.healthy.Load() }
func (b *Backend) SetHealthy(ok bool) { b.healthy.Store(ok) }

// RecordLatency updates the EMA of response latency (alpha = 0.1).
func (b *Backend) RecordLatency(d time.Duration) {
	const alpha = 0.1
	prev := b.AvgLatencyNs.Load()
	next := int64(float64(prev)*(1-alpha) + float64(d.Nanoseconds())*alpha)
	b.AvgLatencyNs.Store(next)
}

// AvgLatencyMs returns the average latency in milliseconds (for display).
func (b *Backend) AvgLatencyMs() float64 {
	return float64(b.AvgLatencyNs.Load()) / 1e6
}

