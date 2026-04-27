// Package cache provides a thread-safe, TTL-based in-memory HTTP response cache.
package cache

import (
	"bytes"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type entry struct {
	statusCode int
	headers    http.Header
	body       []byte
	expiresAt  time.Time
}

// Cache is a thread-safe in-memory response store.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]*entry
	maxSize int
	ttl     time.Duration

	hits   atomic.Int64
	misses atomic.Int64
}

// New creates a Cache. maxSize caps the number of entries; ttl is per-entry lifetime.
func New(maxSize int, ttl time.Duration) *Cache {
	c := &Cache{
		entries: make(map[string]*entry, maxSize),
		maxSize: maxSize,
		ttl:     ttl,
	}
	go c.cleanup()
	return c
}

// get returns the stored entry for key, or nil if missing/expired.
func (c *Cache) get(key string) *entry {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return nil
	}
	return e
}

// set stores a response. If at capacity, one random entry is evicted.
func (c *Cache) set(key string, statusCode int, headers http.Header, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.entries) >= c.maxSize {
		for k := range c.entries { // evict first entry (map-random)
			delete(c.entries, k)
			break
		}
	}
	h := make(http.Header, len(headers))
	for k, v := range headers {
		h[k] = v
	}
	c.entries[key] = &entry{
		statusCode: statusCode,
		headers:    h,
		body:       append([]byte(nil), body...),
		expiresAt:  time.Now().Add(c.ttl),
	}
}

// Clear removes all cached entries.
func (c *Cache) Clear() {
	c.mu.Lock()
	c.entries = make(map[string]*entry, c.maxSize)
	c.mu.Unlock()
}

// Stats returns hit/miss counts and current size.
func (c *Cache) Stats() (hits, misses int64, size int) {
	c.mu.RLock()
	size = len(c.entries)
	c.mu.RUnlock()
	return c.hits.Load(), c.misses.Load(), size
}

// cleanup evicts expired entries every minute.
func (c *Cache) cleanup() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		c.mu.Lock()
		for k, e := range c.entries {
			if now.After(e.expiresAt) {
				delete(c.entries, k)
			}
		}
		c.mu.Unlock()
	}
}

// Middleware returns an http.Handler that:
//   - serves GET responses from cache (X-Tiding-Cache: HIT)
//   - caches new 200 GET responses (X-Tiding-Cache: MISS)
//   - passes all other methods through unchanged
func (c *Cache) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only cache safe, idempotent GET requests.
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}

		key := r.URL.RequestURI()

		if e := c.get(key); e != nil {
			c.hits.Add(1)
			for k, vs := range e.headers {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.Header().Set("X-Tiding-Cache", "HIT")
			w.WriteHeader(e.statusCode)
			w.Write(e.body) //nolint:errcheck
			return
		}

		// Buffer the response so we can (a) cache it and (b) add headers.
		rec := &recorder{header: make(http.Header), code: http.StatusOK}
		next.ServeHTTP(rec, r)

		// Only cache successful responses.
		if rec.code == http.StatusOK {
			c.set(key, rec.code, rec.header, rec.buf.Bytes())
		}
		c.misses.Add(1)

		// Write the buffered response to the real ResponseWriter.
		for k, vs := range rec.header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.Header().Set("X-Tiding-Cache", "MISS")
		w.WriteHeader(rec.code)
		w.Write(rec.buf.Bytes()) //nolint:errcheck
	})
}

// recorder captures a full HTTP response for inspection before sending.
type recorder struct {
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (r *recorder) Header() http.Header        { return r.header }
func (r *recorder) WriteHeader(code int)        { r.code = code }
func (r *recorder) Write(b []byte) (int, error) { return r.buf.Write(b) }
