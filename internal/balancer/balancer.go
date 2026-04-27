// Package balancer provides the Balancer interface and all load-balancing
// algorithms supported by Tiding.
package balancer

import "fmt"

// Balancer selects the next backend to serve a request.
type Balancer interface {
	// Next picks a healthy backend. clientIP is used by IPHash.
	Next(clientIP string) *Backend
	// Backends returns all registered backends (healthy + unhealthy).
	Backends() []*Backend
	// Add registers a new backend (starts healthy).
	Add(b *Backend)
	// Remove deregisters the backend whose URL.Host matches host.
	Remove(host string) bool
	// Name returns the algorithm identifier.
	Name() string
}

// New creates a Balancer for the given algorithm using the provided backends.
// Valid algorithm values: "round_robin", "least_connections", "ip_hash", "least_time".
func New(algorithm string, urls []string, weights []int) (Balancer, error) {
	backends, err := buildBackends(urls, weights)
	if err != nil {
		return nil, err
	}
	return newFromBackends(algorithm, backends)
}

func newFromBackends(algorithm string, backends []*Backend) (Balancer, error) {
	switch algorithm {
	case "", "round_robin":
		return NewRoundRobin(backends), nil
	case "least_connections":
		return NewLeastConn(backends), nil
	case "ip_hash":
		return NewIPHash(backends), nil
	case "least_time":
		return NewLeastTime(backends), nil
	default:
		return nil, fmt.Errorf("balancer: unknown algorithm %q", algorithm)
	}
}

func buildBackends(urls []string, weights []int) ([]*Backend, error) {
	backends := make([]*Backend, 0, len(urls))
	for i, u := range urls {
		w := 1
		if i < len(weights) && weights[i] > 0 {
			w = weights[i]
		}
		b, err := NewBackend(u, w)
		if err != nil {
			return nil, fmt.Errorf("balancer: invalid backend URL %q: %w", u, err)
		}
		backends = append(backends, b)
	}
	return backends, nil
}
