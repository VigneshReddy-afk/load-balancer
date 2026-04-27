package balancer

import (
	"fmt"
	"sync"
	"sync/atomic"
)

// Manager wraps a Balancer and allows hot-swapping the algorithm at runtime
// without dropping any in-flight requests.
type Manager struct {
	mu       sync.RWMutex
	current  Balancer
	totalReq atomic.Int64 // all-time request counter
}

// NewManager wraps an initial Balancer.
func NewManager(b Balancer) *Manager {
	return &Manager{current: b}
}

// Next delegates to the current algorithm and increments the global counter.
func (m *Manager) Next(clientIP string) *Backend {
	m.mu.RLock()
	b := m.current
	m.mu.RUnlock()
	m.totalReq.Add(1)
	return b.Next(clientIP)
}

// Switch replaces the active algorithm, transferring all existing backends.
// The transition is atomic — no request sees a half-migrated state.
func (m *Manager) Switch(algorithm string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	backends := m.current.Backends()
	nb, err := newFromBackends(algorithm, backends)
	if err != nil {
		return err
	}
	m.current = nb
	return nil
}

// Add registers a new backend with the active balancer.
func (m *Manager) Add(rawURL string, weight int) error {
	b, err := NewBackend(rawURL, weight)
	if err != nil {
		return fmt.Errorf("manager: %w", err)
	}
	m.mu.Lock()
	m.current.Add(b)
	m.mu.Unlock()
	return nil
}

// Remove deregisters a backend by host.
func (m *Manager) Remove(host string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current.Remove(host)
}

// Backends returns a snapshot of current backends.
func (m *Manager) Backends() []*Backend {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current.Backends()
}

// AlgorithmName returns the active algorithm name.
func (m *Manager) AlgorithmName() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current.Name()
}

// TotalRequests returns the total number of requests routed since startup.
func (m *Manager) TotalRequests() int64 {
	return m.totalReq.Load()
}
