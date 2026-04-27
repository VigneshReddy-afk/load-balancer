package balancer

import "sync"

// RoundRobin implements smooth weighted round-robin (Nginx's algorithm).
// A backend with weight 2 gets twice the traffic, spread evenly.
type RoundRobin struct {
	mu       sync.Mutex
	backends []*Backend
	current  []int // per-backend running weight
}

func NewRoundRobin(backends []*Backend) *RoundRobin {
	return &RoundRobin{
		backends: backends,
		current:  make([]int, len(backends)),
	}
}

func (rr *RoundRobin) Name() string { return "round_robin" }

func (rr *RoundRobin) Next(_ string) *Backend {
	rr.mu.Lock()
	defer rr.mu.Unlock()

	total := 0
	var best *Backend
	bestIdx := -1

	for i, b := range rr.backends {
		if !b.IsHealthy() {
			continue
		}
		rr.current[i] += b.Weight
		total += b.Weight
		if best == nil || rr.current[i] > rr.current[bestIdx] {
			best = b
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		rr.current[bestIdx] -= total
	}
	return best
}

func (rr *RoundRobin) Backends() []*Backend {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	cp := make([]*Backend, len(rr.backends))
	copy(cp, rr.backends)
	return cp
}

func (rr *RoundRobin) Add(b *Backend) {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	rr.backends = append(rr.backends, b)
	rr.current = append(rr.current, 0)
}

func (rr *RoundRobin) Remove(host string) bool {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	for i, b := range rr.backends {
		if b.URL.Host == host {
			rr.backends = append(rr.backends[:i], rr.backends[i+1:]...)
			rr.current = append(rr.current[:i], rr.current[i+1:]...)
			return true
		}
	}
	return false
}
