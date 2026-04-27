// Package admin exposes a REST management API for Tiding.
//
// Endpoints (all under /admin/):
//
//	GET  /admin/status           — global stats (algorithm, total reqs, cache hit ratio)
//	GET  /admin/backends         — list all backends with per-backend metrics
//	POST /admin/backends         — add a backend  {"url":"http://...","weight":1}
//	DELETE /admin/backends/{host} — remove a backend by host:port
//	PUT  /admin/algorithm        — switch algorithm {"algorithm":"least_connections"}
//	POST /admin/cache/clear      — flush the response cache
package admin

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tiding/tiding/internal/balancer"
	"github.com/tiding/tiding/internal/cache"
)

// API is the admin HTTP handler.
type API struct {
	manager *balancer.Manager
	cache   *cache.Cache
	startAt time.Time
}

// New creates an API and registers all routes on mux.
func New(manager *balancer.Manager, c *cache.Cache) *API {
	return &API{manager: manager, cache: c, startAt: time.Now()}
}

// Handler returns an http.Handler for the /admin/ sub-tree.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/admin/status", a.handleStatus)
	mux.HandleFunc("/admin/backends", a.handleBackends)
	mux.HandleFunc("/admin/backends/", a.handleBackendDelete)
	mux.HandleFunc("/admin/algorithm", a.handleAlgorithm)
	mux.HandleFunc("/admin/cache/clear", a.handleCacheClear)
	return mux
}

// ── /admin/status ────────────────────────────────────────────────────────────

type statusResponse struct {
	Algorithm    string        `json:"algorithm"`
	Uptime       string        `json:"uptime"`
	TotalReqs    int64         `json:"total_requests"`
	CacheHits    int64         `json:"cache_hits"`
	CacheMisses  int64         `json:"cache_misses"`
	CacheSize    int           `json:"cache_entries"`
	BackendCount int           `json:"backend_count"`
	HealthyCount int           `json:"healthy_backends"`
}

func (a *API) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hits, misses, size := a.cache.Stats()
	backends := a.manager.Backends()
	healthy := 0
	for _, b := range backends {
		if b.IsHealthy() {
			healthy++
		}
	}
	writeJSON(w, statusResponse{
		Algorithm:    a.manager.AlgorithmName(),
		Uptime:       time.Since(a.startAt).Round(time.Second).String(),
		TotalReqs:    a.manager.TotalRequests(),
		CacheHits:    hits,
		CacheMisses:  misses,
		CacheSize:    size,
		BackendCount: len(backends),
		HealthyCount: healthy,
	})
}

// ── /admin/backends (GET + POST) ─────────────────────────────────────────────

type backendInfo struct {
	URL          string  `json:"url"`
	Weight       int     `json:"weight"`
	Healthy      bool    `json:"healthy"`
	ActiveConns  int64   `json:"active_connections"`
	TotalConns   int64   `json:"total_connections"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

type addBackendRequest struct {
	URL    string `json:"url"`
	Weight int    `json:"weight"`
}

func (a *API) handleBackends(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		backends := a.manager.Backends()
		infos := make([]backendInfo, len(backends))
		for i, b := range backends {
			infos[i] = backendInfo{
				URL:          b.URL.String(),
				Weight:       b.Weight,
				Healthy:      b.IsHealthy(),
				ActiveConns:  b.ActiveConns.Load(),
				TotalConns:   b.TotalConns.Load(),
				AvgLatencyMs: b.AvgLatencyMs(),
			}
		}
		writeJSON(w, infos)

	case http.MethodPost:
		var req addBackendRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		if req.URL == "" {
			http.Error(w, "url is required", http.StatusBadRequest)
			return
		}
		if req.Weight <= 0 {
			req.Weight = 1
		}
		if err := a.manager.Add(req.URL, req.Weight); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		slog.Info("admin: backend added", "url", req.URL)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]string{"status": "added", "url": req.URL})

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ── /admin/backends/{host} (DELETE) ──────────────────────────────────────────

func (a *API) handleBackendDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host := strings.TrimPrefix(r.URL.Path, "/admin/backends/")
	if host == "" {
		http.Error(w, "host is required in path: /admin/backends/{host:port}", http.StatusBadRequest)
		return
	}
	if !a.manager.Remove(host) {
		http.Error(w, "backend not found: "+host, http.StatusNotFound)
		return
	}
	slog.Info("admin: backend removed", "host", host)
	writeJSON(w, map[string]string{"status": "removed", "host": host})
}

// ── /admin/algorithm (PUT) ───────────────────────────────────────────────────

type algorithmRequest struct {
	Algorithm string `json:"algorithm"`
}

func (a *API) handleAlgorithm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req algorithmRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := a.manager.Switch(req.Algorithm); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	slog.Info("admin: algorithm switched", "algorithm", req.Algorithm)
	writeJSON(w, map[string]string{"status": "switched", "algorithm": req.Algorithm})
}

// ── /admin/cache/clear (POST) ────────────────────────────────────────────────

func (a *API) handleCacheClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.cache.Clear()
	slog.Info("admin: cache cleared")
	writeJSON(w, map[string]string{"status": "cleared"})
}

// ── helpers ──────────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v) //nolint:errcheck
}
