// Package circuitbreaker implements the classic three-state circuit breaker pattern.
//
// States:
//
//	CLOSED   — normal operation, all requests pass through
//	OPEN     — backend is failing; all requests are rejected immediately
//	HALF_OPEN — cooldown expired; one probe request is allowed through to test recovery
//
// Transition rules:
//
//	CLOSED  → OPEN      : failure count reaches maxFailures within the sliding window
//	OPEN    → HALF_OPEN : resetTimeout has elapsed since the breaker opened
//	HALF_OPEN → CLOSED  : the probe request succeeds  (RecordSuccess called)
//	HALF_OPEN → OPEN    : the probe request fails     (RecordFailure called)
package circuitbreaker

import (
	"sync"
	"time"
)

// State represents the current circuit-breaker state.
type State int

const (
	StateClosed   State = iota // requests flow normally
	StateOpen                  // requests are rejected
	StateHalfOpen              // one probe request is allowed
)

func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half_open"
	default:
		return "unknown"
	}
}

// Breaker is a thread-safe circuit breaker for a single backend.
type Breaker struct {
	mu sync.Mutex

	maxFailures  int           // failures needed within the window to open
	resetTimeout time.Duration // how long to stay OPEN before trying HALF_OPEN

	state       State
	failures    int       // rolling failure count
	lastFailure time.Time // time of the most recent failure
	openUntil   time.Time // when the breaker may transition to HALF_OPEN
}

// New creates a Breaker.
//
//	maxFailures   — number of consecutive failures that open the breaker (e.g. 5)
//	resetTimeout  — how long to stay OPEN before probing again (e.g. 30s)
func New(maxFailures int, resetTimeout time.Duration) *Breaker {
	return &Breaker{
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
		state:        StateClosed,
	}
}

// Allow reports whether a request should be forwarded to the backend.
// Call RecordSuccess or RecordFailure after the request completes.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateClosed:
		return true

	case StateOpen:
		if time.Now().After(b.openUntil) {
			// Cooldown over — let one probe request through.
			b.state = StateHalfOpen
			return true
		}
		return false

	case StateHalfOpen:
		// Already probing — block additional requests until the probe resolves.
		return false
	}
	return true
}

// RecordSuccess is called after a request completes successfully.
// Resets the breaker to CLOSED regardless of the current state.
func (b *Breaker) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = StateClosed
	b.failures = 0
}

// RecordFailure is called after a request fails (transport error or 502).
// Increments the failure counter; opens the breaker if the threshold is reached.
func (b *Breaker) RecordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()

	// Reset the counter if the last failure is older than resetTimeout —
	// this gives a sliding window rather than a forever-accumulating count.
	if !b.lastFailure.IsZero() && now.Sub(b.lastFailure) > b.resetTimeout {
		b.failures = 0
	}
	b.failures++
	b.lastFailure = now

	if b.failures >= b.maxFailures {
		b.state = StateOpen
		b.openUntil = now.Add(b.resetTimeout)
	}
}

// State returns the current state (for metrics / admin display).
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// IsOpen returns true when the breaker is rejecting all requests.
func (b *Breaker) IsOpen() bool {
	return b.State() == StateOpen
}
