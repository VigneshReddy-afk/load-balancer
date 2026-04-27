package balancer

import "sync"

// LeastConn routes each request to the backend with the fewest active connections.
// Ideal for long-running tasks like streaming or file uploads.
type LeastConn struct {
	mu       sync.RWMutex
	backends []*Backend
}

func NewLeastConn(backends []*Backend) *LeastConn {
	return &LeastConn{backends: backends}
}

func (lc *LeastConn) Name() string { return "least_connections" }

func (lc *LeastConn) Next(_ string) *Backend {
	lc.mu.RLock()
	defer lc.mu.RUnlock()

	var best *Backend
	var bestConns int64 = -1

	for _, b := range lc.backends {
		if !b.IsHealthy() {
			continue
		}
		c := b.ActiveConns.Load()
		if best == nil || c < bestConns {
			best = b
			bestConns = c
		}
	}
	return best
}

func (lc *LeastConn) Backends() []*Backend {
	lc.mu.RLock()
	defer lc.mu.RUnlock()
	cp := make([]*Backend, len(lc.backends))
	copy(cp, lc.backends)
	return cp
}

func (lc *LeastConn) Add(b *Backend) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	lc.backends = append(lc.backends, b)
}

func (lc *LeastConn) Remove(host string) bool {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	for i, b := range lc.backends {
		if b.URL.Host == host {
			lc.backends = append(lc.backends[:i], lc.backends[i+1:]...)
			return true
		}
	}
	return false
}
