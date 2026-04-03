// Package health implements the background health-check loop that probes
// each backend on a configurable schedule and updates pool state.
package health

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/loadbalancer/config"
	"github.com/loadbalancer/internal/pool"
)

// Checker runs periodic HTTP probes against every backend in the pool.
type Checker struct {
	pool   *pool.Pool
	cfg    config.HealthConfig
	client *http.Client
	log    *slog.Logger
}

// New creates a Checker.
func New(p *pool.Pool, cfg config.HealthConfig, log *slog.Logger) *Checker {
	return &Checker{
		pool: p,
		cfg:  cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
			// Don't follow redirects – a redirect is not a healthy 200.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		log: log.With("component", "health_checker"),
	}
}

// Run starts the health-check loop and blocks until ctx is cancelled.
func (c *Checker) Run(ctx context.Context) {
	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()

	// Run an immediate check cycle so we don't start with stale state.
	c.checkAll(ctx)

	for {
		select {
		case <-ctx.Done():
			c.log.Info("health checker stopping")
			return
		case <-ticker.C:
			c.checkAll(ctx)
		}
	}
}

// checkAll probes every backend concurrently.
func (c *Checker) checkAll(ctx context.Context) {
	backends := c.pool.All()
	// Run each probe in its own goroutine so slow probes don't serialize.
	done := make(chan struct{}, len(backends))
	for _, b := range backends {
		b := b
		go func() {
			defer func() { done <- struct{}{} }()
			c.probe(ctx, b)
		}()
	}
	// Wait for all probes to finish before returning.
	for range backends {
		<-done
	}
}

// probe performs a single HTTP health check against backend b.
func (c *Checker) probe(ctx context.Context, b *pool.Backend) {
	target := fmt.Sprintf("%s%s", b.URL.String(), c.cfg.Path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		c.log.Error("health probe request build failed",
			"backend", b.URL.String(), "error", err)
		c.applyResult(b, false)
		return
	}
	req.Header.Set("User-Agent", "LB-HealthChecker/1.0")

	resp, err := c.client.Do(req)
	if err != nil {
		c.log.Debug("health probe failed",
			"backend", b.URL.String(), "error", err)
		c.applyResult(b, false)
		return
	}
	_ = resp.Body.Close()

	success := c.isSuccess(resp.StatusCode)
	c.applyResult(b, success)
}

// isSuccess checks whether the HTTP status code is in the allow-list.
func (c *Checker) isSuccess(code int) bool {
	for _, s := range c.cfg.SuccessCodes {
		if s == code {
			return true
		}
	}
	return false
}

// applyResult feeds the probe outcome into the threshold counter on the
// backend and transitions health state when thresholds are crossed.
func (c *Checker) applyResult(b *pool.Backend, success bool) {
	wasHealthy := b.IsHealthy()
	markUp, markDown := b.RecordCheckResult(
		success,
		c.cfg.HealthyThreshold,
		c.cfg.UnhealthyThreshold,
	)

	switch {
	case markDown && wasHealthy:
		b.SetHealthy(false)
		c.log.Warn("backend marked UNHEALTHY",
			"backend", b.URL.String(),
			"threshold", c.cfg.UnhealthyThreshold)
	case markUp && !wasHealthy:
		b.SetHealthy(true)
		c.log.Info("backend marked HEALTHY",
			"backend", b.URL.String(),
			"threshold", c.cfg.HealthyThreshold)
	default:
		// No state change; log at debug level only.
		c.log.Debug("health probe result",
			"backend", b.URL.String(),
			"success", success,
			"healthy", b.IsHealthy())
	}
}
