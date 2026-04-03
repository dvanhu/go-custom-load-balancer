package config

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// Config is the top-level configuration for the load balancer.
type Config struct {
	Server   ServerConfig   `json:"server"`
	Pool     PoolConfig     `json:"pool"`
	Health   HealthConfig   `json:"health"`
	Balancer BalancerConfig `json:"balancer"`
	Metrics  MetricsConfig  `json:"metrics"`
}

// ServerConfig holds listener settings.
type ServerConfig struct {
	Port            int           `json:"port"`
	ReadTimeout     time.Duration `json:"read_timeout"`
	WriteTimeout    time.Duration `json:"write_timeout"`
	IdleTimeout     time.Duration `json:"idle_timeout"`
	ShutdownTimeout time.Duration `json:"shutdown_timeout"`
}

// PoolConfig defines the backend pool.
type PoolConfig struct {
	Backends      []BackendConfig `json:"backends"`
	MaxRetries    int             `json:"max_retries"`
	RetryDelay    time.Duration   `json:"retry_delay"`
	BackendTimeout time.Duration  `json:"backend_timeout"`
}

// BackendConfig defines a single upstream server.
type BackendConfig struct {
	URL    string `json:"url"`
	Weight int    `json:"weight"` // for future weighted round-robin
}

// HealthConfig controls health check behavior.
type HealthConfig struct {
	Interval     time.Duration `json:"interval"`
	Timeout      time.Duration `json:"timeout"`
	Path         string        `json:"path"`
	SuccessCodes []int         `json:"success_codes"`
	// Thresholds before marking up/down
	UnhealthyThreshold int `json:"unhealthy_threshold"`
	HealthyThreshold   int `json:"healthy_threshold"`
}

// BalancerConfig selects and tunes the routing algorithm.
type BalancerConfig struct {
	// Algorithm: "round_robin" | "least_conn" | "ip_hash"
	Algorithm  string `json:"algorithm"`
	StickyTTL  time.Duration `json:"sticky_ttl"` // for ip_hash sticky sessions
}

// MetricsConfig enables the optional metrics endpoint.
type MetricsConfig struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
}

// Default returns a sane production default config.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Port:            8080,
			ReadTimeout:     15 * time.Second,
			WriteTimeout:    15 * time.Second,
			IdleTimeout:     60 * time.Second,
			ShutdownTimeout: 30 * time.Second,
		},
		Pool: PoolConfig{
			Backends: []BackendConfig{
				{URL: "http://localhost:3001", Weight: 1},
				{URL: "http://localhost:3002", Weight: 1},
				{URL: "http://localhost:3003", Weight: 1},
			},
			MaxRetries:     2,
			RetryDelay:     50 * time.Millisecond,
			BackendTimeout: 10 * time.Second,
		},
		Health: HealthConfig{
			Interval:           10 * time.Second,
			Timeout:            3 * time.Second,
			Path:               "/health",
			SuccessCodes:       []int{200, 204},
			UnhealthyThreshold: 2,
			HealthyThreshold:   2,
		},
		Balancer: BalancerConfig{
			Algorithm: "round_robin",
			StickyTTL: 30 * time.Minute,
		},
		Metrics: MetricsConfig{
			Enabled: true,
			Path:    "/lb-metrics",
		},
	}
}

// Load reads a JSON config file, falling back to defaults for missing fields.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("reading config %q: %w", path, err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing config %q: %w", path, err)
	}
	return cfg, nil
}
