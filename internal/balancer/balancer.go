// Package balancer provides routing algorithms that select a backend
// from the healthy pool for each incoming request.
package balancer

import (
	"crypto/md5"
	"fmt"
	"math"
	"net/http"
	"sync/atomic"

	"github.com/loadbalancer/internal/pool"
)

// Balancer selects a backend for a given request.
type Balancer interface {
	// Next picks the best backend for the request.
	// Returns nil if no healthy backend is available.
	Next(backends []*pool.Backend, r *http.Request) *pool.Backend
	Name() string
}

// -----------------------------------------------------------------------
// Round Robin
// -----------------------------------------------------------------------

// RoundRobin distributes requests evenly in a circular sequence.
type RoundRobin struct {
	counter uint64
}

func NewRoundRobin() *RoundRobin { return &RoundRobin{} }

func (rr *RoundRobin) Name() string { return "round_robin" }

func (rr *RoundRobin) Next(backends []*pool.Backend, _ *http.Request) *pool.Backend {
	if len(backends) == 0 {
		return nil
	}
	idx := atomic.AddUint64(&rr.counter, 1) - 1
	return backends[idx%uint64(len(backends))]
}

// -----------------------------------------------------------------------
// Least Connections
// -----------------------------------------------------------------------

// LeastConn sends each request to the backend with the fewest active
// in-flight connections, breaking ties by index (stable order).
type LeastConn struct{}

func NewLeastConn() *LeastConn { return &LeastConn{} }

func (lc *LeastConn) Name() string { return "least_conn" }

func (lc *LeastConn) Next(backends []*pool.Backend, _ *http.Request) *pool.Backend {
	if len(backends) == 0 {
		return nil
	}
	var chosen *pool.Backend
	min := int64(math.MaxInt64)
	for _, b := range backends {
		conns := b.ActiveConns()
		if conns < min {
			min = conns
			chosen = b
		}
	}
	return chosen
}

// -----------------------------------------------------------------------
// IP Hash (sticky sessions)
// -----------------------------------------------------------------------

// IPHash hashes the client IP to consistently route a single client to
// the same backend (as long as the backend is healthy).
type IPHash struct{}

func NewIPHash() *IPHash { return &IPHash{} }

func (ih *IPHash) Name() string { return "ip_hash" }

func (ih *IPHash) Next(backends []*pool.Backend, r *http.Request) *pool.Backend {
	if len(backends) == 0 {
		return nil
	}
	ip := clientIP(r)
	hash := md5.Sum([]byte(ip))
	// Use first 8 bytes as uint64
	var n uint64
	for i := 0; i < 8; i++ {
		n = n<<8 | uint64(hash[i])
	}
	return backends[n%uint64(len(backends))]
}

// clientIP extracts the real client IP, honouring X-Forwarded-For.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return xff
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}
	// Fall back to the remote address, stripping the port.
	host := r.RemoteAddr
	for i := len(host) - 1; i >= 0; i-- {
		if host[i] == ':' {
			host = host[:i]
			break
		}
	}
	return host
}

// -----------------------------------------------------------------------
// Factory
// -----------------------------------------------------------------------

// New returns a Balancer for the given algorithm name.
func New(algorithm string) (Balancer, error) {
	switch algorithm {
	case "round_robin", "":
		return NewRoundRobin(), nil
	case "least_conn":
		return NewLeastConn(), nil
	case "ip_hash":
		return NewIPHash(), nil
	default:
		return nil, fmt.Errorf("unknown balancer algorithm %q", algorithm)
	}
}
