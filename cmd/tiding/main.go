// Tiding — high-performance, multi-algorithm load balancer.
//
// 7-Layer pipeline (outermost → innermost):
//
//	Layer 1 — Logger        : structured request logging with timing
//	Layer 2 — TLS           : SSL termination (net/http TLS listener)
//	Layer 3 — Rate Limiter  : per-IP token-bucket (blocks abuse early)
//	Layer 4 — Cache         : in-memory TTL cache for GET responses
//	Layer 5 — Router        : algorithm selection (RR / LeastConn / IPHash / LeastTime)
//	Layer 6 — Health Gate   : only healthy backends ever receive traffic
//	Layer 7 — Proxy         : httputil.ReverseProxy + WebSocket TCP tunnel
//
// Additional subsystems:
//
//	Admin API   : REST management on :9090  (add/remove backends, switch algorithm)
//	Metrics     : Prometheus /metrics on :9090 (Grafana-ready)
//	Hot-reload  : fsnotify watches tiding.yaml; algorithm + backends applied live
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/tiding/tiding/internal/admin"
	"github.com/tiding/tiding/internal/balancer"
	"github.com/tiding/tiding/internal/cache"
	"github.com/tiding/tiding/internal/config"
	"github.com/tiding/tiding/internal/health"
	_ "github.com/tiding/tiding/internal/metrics" // side-effect: register all Prometheus metrics
	"github.com/tiding/tiding/internal/proxy"
	"github.com/tiding/tiding/internal/ratelimit"
	tidingTLS "github.com/tiding/tiding/internal/tls"
)

func main() {
	cfgPath := flag.String("config", "tiding.yaml", "path to YAML config file")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		slog.Error("failed to load config", "err", err)
		os.Exit(1)
	}

	// ── Build balancer ────────────────────────────────────────────────────────
	urls := make([]string, len(cfg.Backends))
	weights := make([]int, len(cfg.Backends))
	for i, b := range cfg.Backends {
		urls[i] = b.URL
		weights[i] = b.Weight
	}
	lb, err := balancer.New(cfg.Algorithm, urls, weights)
	if err != nil {
		slog.Error("failed to build balancer", "err", err)
		os.Exit(1)
	}
	manager := balancer.NewManager(lb)
	slog.Info("algorithm active", "name", cfg.Algorithm)

	// ── Background context (cancelled on shutdown) ────────────────────────────
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Layer 6: Health checker (background) ─────────────────────────────────
	checker := health.New(
		manager.Backends(),
		cfg.Health.Path,
		cfg.Health.Interval.Duration,
		cfg.Health.Timeout.Duration,
	)
	go checker.Run(ctx)

	// ── Layer 7: Proxy ────────────────────────────────────────────────────────
	var handler http.Handler = proxy.New(manager)

	// ── Layer 4: Cache ────────────────────────────────────────────────────────
	var responseCache *cache.Cache
	if cfg.Cache.Enabled {
		responseCache = cache.New(cfg.Cache.MaxSize, cfg.Cache.TTL.Duration)
		handler = responseCache.Middleware(handler)
		slog.Info("cache enabled", "ttl", cfg.Cache.TTL.Duration, "max_size", cfg.Cache.MaxSize)
	} else {
		responseCache = cache.New(0, time.Second)
	}

	// ── Layer 3: Rate limiter ─────────────────────────────────────────────────
	if cfg.RateLimit.Enabled {
		rl := ratelimit.New(cfg.RateLimit.RequestsPerSecond, cfg.RateLimit.Burst)
		handler = rl.Middleware(handler)
		slog.Info("rate limiting enabled",
			"rps", cfg.RateLimit.RequestsPerSecond,
			"burst", cfg.RateLimit.Burst)
	}

	// ── Layer 1: Logger ───────────────────────────────────────────────────────
	handler = loggingMiddleware(handler)

	// ── Main mux (proxy traffic + Tiding liveness) ────────────────────────────
	mux := http.NewServeMux()
	mux.HandleFunc("/tiding/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mux.Handle("/", handler)

	srv := &http.Server{
		Addr:         cfg.Server.Addr,
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout.Duration,
		WriteTimeout: cfg.Server.WriteTimeout.Duration,
		IdleTimeout:  cfg.Server.IdleTimeout.Duration,
	}

	// ── Layer 2: TLS termination ──────────────────────────────────────────────
	if cfg.Server.TLS != nil {
		tlsCfg, err := tidingTLS.BuildConfig(cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile)
		if err != nil {
			slog.Error("failed to build TLS config", "err", err)
			os.Exit(1)
		}
		srv.TLSConfig = tlsCfg
	}

	// ── Admin API + Prometheus /metrics (shared port :9090) ───────────────────
	if cfg.Admin.Enabled {
		adminAPI := admin.New(manager, responseCache)
		adminMux := http.NewServeMux()

		// Existing admin routes.
		adminMux.Handle("/admin/", adminAPI.Handler())

		// Prometheus metrics — Grafana scrapes this endpoint.
		adminMux.Handle("/metrics", promhttp.Handler())
		slog.Info("Prometheus metrics exposed", "addr", cfg.Admin.Addr, "path", "/metrics")

		adminSrv := &http.Server{
			Addr:         cfg.Admin.Addr,
			Handler:      adminMux,
			ReadTimeout:  10 * time.Second,
			WriteTimeout: 10 * time.Second,
		}
		go func() {
			slog.Info("admin API listening", "addr", cfg.Admin.Addr)
			if err := adminSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				slog.Error("admin server error", "err", err)
			}
		}()
	}

	// ── Config hot-reload ─────────────────────────────────────────────────────
	if err := config.Watch(*cfgPath, func(newCfg *config.Config) {
		applyConfigChange(manager, newCfg)
	}); err != nil {
		// Non-fatal: hot-reload is a convenience feature; log and continue.
		slog.Warn("config hot-reload unavailable", "err", err)
	} else {
		slog.Info("config hot-reload active", "file", *cfgPath)
	}

	// ── Graceful shutdown ─────────────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-quit
		slog.Info("shutting down Tiding…")
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutCancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			slog.Error("shutdown error", "err", err)
		}
	}()

	// ── Start listening ───────────────────────────────────────────────────────
	if cfg.Server.TLS != nil {
		slog.Info("Tiding listening (HTTPS)", "addr", cfg.Server.Addr)
		err = srv.ListenAndServeTLS(cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile)
	} else {
		slog.Info("Tiding listening (HTTP)", "addr", cfg.Server.Addr)
		err = srv.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
	slog.Info("Tiding stopped")
}

// applyConfigChange applies live-reloadable fields from a new config.
// Fields that require a full restart are logged with a warning.
func applyConfigChange(manager *balancer.Manager, newCfg *config.Config) {
	// 1. Algorithm switch (instant, atomic).
	if err := manager.Switch(newCfg.Algorithm); err != nil {
		slog.Warn("hot-reload: algorithm switch failed", "algorithm", newCfg.Algorithm, "err", err)
	} else {
		slog.Info("hot-reload: algorithm switched", "algorithm", newCfg.Algorithm)
	}

	// 2. Backend pool sync — add new backends, remove deleted ones.
	existing := make(map[string]bool)
	for _, b := range manager.Backends() {
		existing[b.URL.String()] = true
	}
	desired := make(map[string]bool)
	for _, b := range newCfg.Backends {
		desired[b.URL] = true
		if !existing[b.URL] {
			if err := manager.Add(b.URL, b.Weight); err != nil {
				slog.Warn("hot-reload: failed to add backend", "url", b.URL, "err", err)
			} else {
				slog.Info("hot-reload: backend added", "url", b.URL)
			}
		}
	}
	for _, b := range manager.Backends() {
		if !desired[b.URL.String()] {
			manager.Remove(b.URL.Host)
			slog.Info("hot-reload: backend removed", "url", b.URL)
		}
	}

	// 3. Fields that cannot be hot-reloaded without a restart.
	slog.Info("hot-reload complete — rate_limit, cache, and TLS changes require a restart")
}

// loggingMiddleware is Layer 1 — logs every request with method, path, status, and duration.
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rw, r)
		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.code,
			"duration", time.Since(start).Round(time.Millisecond),
			"ip", r.RemoteAddr,
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}
