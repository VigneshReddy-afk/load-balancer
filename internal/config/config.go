// Package config loads and validates Tiding's YAML configuration.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level configuration structure.
type Config struct {
	Server         ServerConfig         `yaml:"server"`
	Backends       []BackendConfig      `yaml:"backends"`
	Algorithm      string               `yaml:"algorithm"` // round_robin | least_connections | ip_hash | least_time
	Health         HealthConfig         `yaml:"health"`
	RateLimit      RateLimitConfig      `yaml:"rate_limit"`
	Cache          CacheConfig          `yaml:"cache"`
	Admin          AdminConfig          `yaml:"admin"`
	CircuitBreaker CircuitBreakerConfig `yaml:"circuit_breaker"`
}

// ServerConfig controls how Tiding listens for incoming traffic.
type ServerConfig struct {
	Addr         string     `yaml:"addr"`
	TLS          *TLSConfig `yaml:"tls,omitempty"`
	ReadTimeout  Duration   `yaml:"read_timeout"`
	WriteTimeout Duration   `yaml:"write_timeout"`
	IdleTimeout  Duration   `yaml:"idle_timeout"`
}

// TLSConfig holds paths to the TLS certificate and private key.
type TLSConfig struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// BackendConfig describes one upstream server.
type BackendConfig struct {
	URL    string `yaml:"url"`
	Weight int    `yaml:"weight"`
}

// HealthConfig controls the background health-check poller.
type HealthConfig struct {
	Path     string   `yaml:"path"`
	Interval Duration `yaml:"interval"`
	Timeout  Duration `yaml:"timeout"`
}

// RateLimitConfig controls the per-IP token-bucket rate limiter.
type RateLimitConfig struct {
	Enabled           bool    `yaml:"enabled"`
	RequestsPerSecond float64 `yaml:"requests_per_second"`
	Burst             int     `yaml:"burst"`
}

// CacheConfig controls the in-memory response cache.
type CacheConfig struct {
	Enabled bool     `yaml:"enabled"`
	TTL     Duration `yaml:"ttl"`
	MaxSize int      `yaml:"max_size"`
}

// AdminConfig controls the management REST API.
type AdminConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

// CircuitBreakerConfig controls the per-backend circuit breaker.
type CircuitBreakerConfig struct {
	// MaxFailures is the number of transport failures within ResetTimeout that opens the breaker.
	MaxFailures int `yaml:"max_failures"`
	// ResetTimeout is how long the breaker stays OPEN before allowing a probe request.
	ResetTimeout Duration `yaml:"reset_timeout"`
}

// Duration is a yaml-friendly wrapper around time.Duration.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	dur, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	d.Duration = dur
	return nil
}

// Load reads and validates a YAML config file.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()

	var cfg Config
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &cfg, cfg.applyDefaults()
}

func (c *Config) applyDefaults() error {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8090"
	}
	if len(c.Backends) == 0 {
		return fmt.Errorf("config: at least one backend must be defined")
	}
	for i, b := range c.Backends {
		if b.URL == "" {
			return fmt.Errorf("config: backend[%d] missing url", i)
		}
		if b.Weight <= 0 {
			c.Backends[i].Weight = 1
		}
	}
	if c.Algorithm == "" {
		c.Algorithm = "round_robin"
	}
	if c.Health.Path == "" {
		c.Health.Path = "/healthz"
	}
	if c.Health.Interval.Duration == 0 {
		c.Health.Interval.Duration = 10 * time.Second
	}
	if c.Health.Timeout.Duration == 0 {
		c.Health.Timeout.Duration = 3 * time.Second
	}
	if c.RateLimit.RequestsPerSecond == 0 {
		c.RateLimit.RequestsPerSecond = 500
	}
	if c.RateLimit.Burst == 0 {
		c.RateLimit.Burst = 1000
	}
	if c.Cache.TTL.Duration == 0 {
		c.Cache.TTL.Duration = 30 * time.Second
	}
	if c.Cache.MaxSize == 0 {
		c.Cache.MaxSize = 1000
	}
	if c.Admin.Addr == "" {
		c.Admin.Addr = ":9090"
	}
	if c.Server.ReadTimeout.Duration == 0 {
		c.Server.ReadTimeout.Duration = 30 * time.Second
	}
	if c.Server.WriteTimeout.Duration == 0 {
		c.Server.WriteTimeout.Duration = 30 * time.Second
	}
	if c.Server.IdleTimeout.Duration == 0 {
		c.Server.IdleTimeout.Duration = 60 * time.Second
	}
	// Circuit breaker defaults: open after 5 failures, stay open for 30 s.
	if c.CircuitBreaker.MaxFailures == 0 {
		c.CircuitBreaker.MaxFailures = 5
	}
	if c.CircuitBreaker.ResetTimeout.Duration == 0 {
		c.CircuitBreaker.ResetTimeout.Duration = 30 * time.Second
	}
	return nil
}
