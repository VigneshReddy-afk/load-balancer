package balancer

import "sync"

// LeastTime routes to the backend with the lowest average response latency.
// The proxy updates each backend's EMA latency after every request.
type LeastTime struct {
	mu       sync.RWMutex
	backends []*Backend
}

func NewLeastTime(backends []*Backend) *LeastTime {
	return &LeastTime{backends: backends}
}

func (lt *LeastTime) Name() string { return "least_time" }

func (lt *LeastTime) Next(_ string) *Backend {
	lt.mu.RLock()
	defer lt.mu.RUnlock()

	var best *Backend
	var bestLat int64 = -1

	for _, b := range lt.backends {
		if !b.IsHealthy() {
			continue
		}
		lat := b.AvgLatencyNs.Load()
		// lat == 0 means no requests yet → treat as best (prefer warm-up).
		if best == nil || lat < bestLat {
			best = b
			bestLat = lat
		}
	}
	return best
}

func (lt *LeastTime) Backends() []*Backend {
	lt.mu.RLock()
	defer lt.mu.RUnlock()
	cp := make([]*Backend, len(lt.backends))
	copy(cp, lt.backends)
	return cp
}

func (lt *LeastTime) Add(b *Backend) {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	lt.backends = append(lt.backends, b)
}

func (lt *LeastTime) Remove(host string) bool {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	for i, b := range lt.backends {
		if b.URL.Host == host {
			lt.backends = append(lt.backends[:i], lt.backends[i+1:]...)
			return true
		}
	}
	return false
}
