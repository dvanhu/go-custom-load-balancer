// Package proxy implements the HTTP reverse-proxy handler.  It selects a
// backend via the balancer, forwards the request, and retries on failure.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/loadbalancer/config"
	"github.com/loadbalancer/internal/balancer"
	"github.com/loadbalancer/internal/metrics"
	"github.com/loadbalancer/internal/pool"
)

// Handler is an http.Handler that forwards requests to upstream backends.
type Handler struct {
	pool      *pool.Pool
	balancer  balancer.Balancer
	cfg       config.PoolConfig
	transport http.RoundTripper
	log       *slog.Logger
}

// New creates a proxy Handler.
func New(
	p *pool.Pool,
	bal balancer.Balancer,
	cfg config.PoolConfig,
	log *slog.Logger,
) *Handler {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   cfg.BackendTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: cfg.BackendTimeout,
	}
	return &Handler{
		pool:      p,
		balancer:  bal,
		cfg:       cfg,
		transport: transport,
		log:       log.With("component", "proxy"),
	}
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	metrics.Global.IncTotal()

	err := h.forward(w, r)

	latency := time.Since(start)
	metrics.Global.AddLatency(latency)

	if err != nil {
		metrics.Global.IncFailed()
		h.log.Error("all backends failed",
			"path", r.URL.Path,
			"method", r.Method,
			"error", err,
			"duration_ms", latency.Milliseconds(),
		)
		http.Error(w, "Service Unavailable: all backends are down",
			http.StatusServiceUnavailable)
		return
	}
	metrics.Global.IncSuccess()
}

// forward tries healthy backends with retry logic.
// Returns nil on success, an error only when every attempt is exhausted.
func (h *Handler) forward(w http.ResponseWriter, r *http.Request) error {
	maxAttempts := h.cfg.MaxRetries + 1 // 1 initial + N retries
	tried := map[*pool.Backend]bool{}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		healthy := h.pool.Healthy()
		// Filter out already-tried backends so we don't retry the same host.
		candidates := make([]*pool.Backend, 0, len(healthy))
		for _, b := range healthy {
			if !tried[b] {
				candidates = append(candidates, b)
			}
		}
		if len(candidates) == 0 {
			return fmt.Errorf("no healthy backends available (attempt %d)", attempt+1)
		}

		backend := h.balancer.Next(candidates, r)
		if backend == nil {
			return errors.New("balancer returned nil backend")
		}
		tried[backend] = true

		if attempt > 0 {
			metrics.Global.IncRetry()
			h.log.Warn("retrying request",
				"attempt", attempt+1,
				"backend", backend.URL.String(),
				"path", r.URL.Path,
			)
			time.Sleep(h.cfg.RetryDelay)
		} else {
			h.log.Debug("forwarding request",
				"backend", backend.URL.String(),
				"path", r.URL.Path,
				"method", r.Method,
			)
		}

		err := h.doRequest(w, r, backend)
		if err == nil {
			return nil // success
		}

		h.log.Warn("backend request failed",
			"backend", backend.URL.String(),
			"path", r.URL.Path,
			"error", err,
		)
		backend.RecordFailure()
	}

	return fmt.Errorf("exhausted %d attempt(s)", maxAttempts)
}

// doRequest performs the actual upstream HTTP call and streams the response.
func (h *Handler) doRequest(w http.ResponseWriter, r *http.Request, b *pool.Backend) error {
	b.IncrConnections()
	defer b.DecrConnections()

	// Build the outbound request.
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.BackendTimeout)
	defer cancel()

	outURL := *b.URL // shallow copy
	outURL.Path = r.URL.Path
	outURL.RawQuery = r.URL.RawQuery

	outReq, err := http.NewRequestWithContext(ctx, r.Method, outURL.String(), r.Body)
	if err != nil {
		return fmt.Errorf("building upstream request: %w", err)
	}

	// Copy headers, adding proxy headers.
	copyHeaders(outReq.Header, r.Header)
	setProxyHeaders(outReq, r)

	resp, err := h.transport.RoundTrip(outReq)
	if err != nil {
		return fmt.Errorf("upstream round-trip: %w", err)
	}
	defer resp.Body.Close()

	// Stream the response back.
	copyHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		// The response header is already written; log but don't error.
		h.log.Warn("error streaming response body",
			"backend", b.URL.String(), "error", err)
	}
	return nil
}

// copyHeaders copies headers from src into dst, skipping hop-by-hop headers.
func copyHeaders(dst, src http.Header) {
	hopByHop := map[string]bool{
		"Connection":          true,
		"Keep-Alive":          true,
		"Proxy-Authenticate":  true,
		"Proxy-Authorization": true,
		"Te":                  true,
		"Trailers":            true,
		"Transfer-Encoding":   true,
		"Upgrade":             true,
	}
	for k, vv := range src {
		if hopByHop[k] {
			continue
		}
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

// setProxyHeaders adds standard reverse-proxy headers.
func setProxyHeaders(out, in *http.Request) {
	if prior := in.Header.Get("X-Forwarded-For"); prior != "" {
		out.Header.Set("X-Forwarded-For", prior+", "+in.RemoteAddr)
	} else {
		out.Header.Set("X-Forwarded-For", in.RemoteAddr)
	}
	out.Header.Set("X-Real-IP", in.RemoteAddr)
	out.Header.Set("X-Forwarded-Proto", scheme(in))
	out.Header.Set("X-Forwarded-Host", in.Host)
}

func scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}
