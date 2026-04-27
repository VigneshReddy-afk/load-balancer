package balancer

import (
	"fmt"
	"hash/fnv"
	"sync"
)

// IPHash always routes the same client IP to the same backend.
// This gives sticky sessions without server-side session storage.
type IPHash struct {
	mu       sync.RWMutex
	backends []*Backend
}

func NewIPHash(backends []*Backend) *IPHash {
	return &IPHash{backends: backends}
}

func (ih *IPHash) Name() string { return "ip_hash" }

func (ih *IPHash) Next(clientIP string) *Backend {
	ih.mu.RLock()
	defer ih.mu.RUnlock()

	// Only consider healthy backends.
	healthy := make([]*Backend, 0, len(ih.backends))
	for _, b := range ih.backends {
		if b.IsHealthy() {
			healthy = append(healthy, b)
		}
	}
	if len(healthy) == 0 {
		return nil
	}

	h := fnv.New32a()
	fmt.Fprint(h, clientIP)
	return healthy[int(h.Sum32())%len(healthy)]
}

func (ih *IPHash) Backends() []*Backend {
	ih.mu.RLock()
	defer ih.mu.RUnlock()
	cp := make([]*Backend, len(ih.backends))
	copy(cp, ih.backends)
	return cp
}

func (ih *IPHash) Add(b *Backend) {
	ih.mu.Lock()
	defer ih.mu.Unlock()
	ih.backends = append(ih.backends, b)
}

func (ih *IPHash) Remove(host string) bool {
	ih.mu.Lock()
	defer ih.mu.Unlock()
	for i, b := range ih.backends {
		if b.URL.Host == host {
			ih.backends = append(ih.backends[:i], ih.backends[i+1:]...)
			return true
		}
	}
	return false
}
