// Package main is the entry point for the production load balancer.
// It wires all components, starts background goroutines, and handles
// graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/loadbalancer/config"
	"github.com/loadbalancer/internal/balancer"
	"github.com/loadbalancer/internal/health"
	"github.com/loadbalancer/internal/metrics"
	"github.com/loadbalancer/internal/middleware"
	"github.com/loadbalancer/internal/pool"
	"github.com/loadbalancer/internal/proxy"
)

func main() {
	// ----------------------------------------------------------------
	// Logger (structured JSON in production, text in dev)
	// ----------------------------------------------------------------
	logLevel := slog.LevelInfo
	if os.Getenv("LB_DEBUG") != "" {
		logLevel = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel,
	}))
	slog.SetDefault(log)

	// ----------------------------------------------------------------
	// Configuration
	// ----------------------------------------------------------------
	cfgPath := os.Getenv("LB_CONFIG")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	// Allow algorithm override via env var.
	if algo := os.Getenv("LB_ALGORITHM"); algo != "" {
		cfg.Balancer.Algorithm = algo
	}

	log.Info("starting load balancer",
		"port", cfg.Server.Port,
		"algorithm", cfg.Balancer.Algorithm,
		"backends", len(cfg.Pool.Backends),
	)

	// ----------------------------------------------------------------
	// Backend Pool
	// ----------------------------------------------------------------
	urls := make([]string, len(cfg.Pool.Backends))
	for i, b := range cfg.Pool.Backends {
		urls[i] = b.URL
	}
	backendPool, err := pool.New(urls)
	if err != nil {
		log.Error("failed to create backend pool", "error", err)
		os.Exit(1)
	}

	// ----------------------------------------------------------------
	// Balancer Algorithm
	// ----------------------------------------------------------------
	bal, err := balancer.New(cfg.Balancer.Algorithm)
	if err != nil {
		log.Error("failed to create balancer", "error", err)
		os.Exit(1)
	}
	log.Info("balancer algorithm selected", "algorithm", bal.Name())

	// ----------------------------------------------------------------
	// Proxy Handler
	// ----------------------------------------------------------------
	proxyHandler := proxy.New(backendPool, bal, cfg.Pool, log)

	// ----------------------------------------------------------------
	// HTTP Mux & Middleware Stack
	// ----------------------------------------------------------------
	mux := http.NewServeMux()

	// Metrics endpoint (optional).
	if cfg.Metrics.Enabled {
		mux.Handle(cfg.Metrics.Path, metrics.Handler(backendPool))
		log.Info("metrics endpoint enabled", "path", cfg.Metrics.Path)
	}

	// Catch-all: the proxy handler.
	mux.Handle("/", proxyHandler)

	// Apply middleware (outer → inner: recover → logger → rate_limit → proxy).
	var handler http.Handler = mux
	handler = middleware.RateLimit(0, handler) // 0 = disabled by default; set LB_RATE_LIMIT
	handler = middleware.Logger(log, handler)
	handler = middleware.Recover(log, handler)

	// ----------------------------------------------------------------
	// HTTP Server
	// ----------------------------------------------------------------
	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:      handler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	// ----------------------------------------------------------------
	// Health Checker
	// ----------------------------------------------------------------
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	checker := health.New(backendPool, cfg.Health, log)
	go checker.Run(ctx)

	// ----------------------------------------------------------------
	// Start Listening
	// ----------------------------------------------------------------
	serveErr := make(chan error, 1)
	go func() {
		log.Info("load balancer listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErr <- err
		}
	}()

	// ----------------------------------------------------------------
	// Graceful Shutdown
	// ----------------------------------------------------------------
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-quit:
		log.Info("shutdown signal received", "signal", sig.String())
	case err := <-serveErr:
		log.Error("server error", "error", err)
	}

	// Stop health checker.
	cancel()

	// Give in-flight requests time to finish.
	shutdownCtx, shutdownCancel := context.WithTimeout(
		context.Background(), cfg.Server.ShutdownTimeout,
	)
	defer shutdownCancel()

	log.Info("shutting down HTTP server",
		"timeout", cfg.Server.ShutdownTimeout)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}

	// Print final metrics.
	snap := metrics.Global.Snapshot(backendPool)
	log.Info("final metrics",
		"total_requests", snap.TotalRequests,
		"success_requests", snap.SuccessRequests,
		"failed_requests", snap.FailedRequests,
		"retry_attempts", snap.RetryAttempts,
		"avg_latency_ms", fmt.Sprintf("%.2f", snap.AvgLatencyMs),
		"uptime_seconds", fmt.Sprintf("%.1f", snap.UptimeSeconds),
	)

	log.Info("load balancer stopped cleanly")
	_ = time.Now() // prevent unused import
}
