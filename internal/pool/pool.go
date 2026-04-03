// Package pool manages the set of upstream backend servers, tracking their
// health state, connection counts, and providing thread-safe access.
package pool

import (
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// State represents the health state of a backend.
type State int32

const (
	StateHealthy   State = iota
	StateUnhealthy State = iota
)

func (s State) String() string {
	if s == StateHealthy {
		return "healthy"
	}
	return "unhealthy"
}

// Backend represents a single upstream server.
type Backend struct {
	URL *url.URL

	// Health state – updated atomically so reads never need a lock.
	state State

	// Consecutive health check failures / successes for threshold logic.
	failCount    int32
	successCount int32

	// Active connections (for least-connections algorithm).
	activeConns int64

	// Total requests served (for metrics).
	totalRequests int64
	totalFailures int64

	// Timestamps
	lastChecked time.Time
	mu          sync.RWMutex // guards lastChecked and the threshold counters
}

// NewBackend constructs a Backend from a raw URL string.
func NewBackend(rawURL string) (*Backend, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid backend URL %q: %w", rawURL, err)
	}
	return &Backend{
		URL:   u,
		state: StateHealthy, // assume healthy until proven otherwise
	}, nil
}

// IsHealthy returns true when the backend is currently considered healthy.
func (b *Backend) IsHealthy() bool {
	return State(atomic.LoadInt32((*int32)(&b.state))) == StateHealthy
}

// SetHealthy marks the backend as healthy or unhealthy.
func (b *Backend) SetHealthy(healthy bool) {
	if healthy {
		atomic.StoreInt32((*int32)(&b.state), int32(StateHealthy))
	} else {
		atomic.StoreInt32((*int32)(&b.state), int32(StateUnhealthy))
	}
	b.mu.Lock()
	b.lastChecked = time.Now()
	b.mu.Unlock()
}

// RecordCheckResult increments the appropriate streak counter and returns
// whether the health state should flip, given the threshold.
// It returns (shouldMarkHealthy, shouldMarkUnhealthy).
func (b *Backend) RecordCheckResult(success bool, healthyThresh, unhealthyThresh int) (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if success {
		b.successCount++
		b.failCount = 0
		if int(b.successCount) >= healthyThresh {
			b.successCount = 0
			return true, false
		}
	} else {
		b.failCount++
		b.successCount = 0
		if int(b.failCount) >= unhealthyThresh {
			b.failCount = 0
			return false, true
		}
	}
	return false, false
}

// IncrConnections atomically increments the active connection count.
func (b *Backend) IncrConnections() {
	atomic.AddInt64(&b.activeConns, 1)
	atomic.AddInt64(&b.totalRequests, 1)
}

// DecrConnections atomically decrements the active connection count.
func (b *Backend) DecrConnections() {
	atomic.AddInt64(&b.activeConns, -1)
}

// RecordFailure increments the failure counter.
func (b *Backend) RecordFailure() {
	atomic.AddInt64(&b.totalFailures, 1)
}

// ActiveConns returns current in-flight requests.
func (b *Backend) ActiveConns() int64 {
	return atomic.LoadInt64(&b.activeConns)
}

// Stats returns a snapshot of metrics for this backend.
func (b *Backend) Stats() BackendStats {
	b.mu.RLock()
	checked := b.lastChecked
	b.mu.RUnlock()
	return BackendStats{
		URL:           b.URL.String(),
		State:         State(atomic.LoadInt32((*int32)(&b.state))).String(),
		ActiveConns:   atomic.LoadInt64(&b.activeConns),
		TotalRequests: atomic.LoadInt64(&b.totalRequests),
		TotalFailures: atomic.LoadInt64(&b.totalFailures),
		LastChecked:   checked,
	}
}

// BackendStats is a snapshot of backend health and traffic data.
type BackendStats struct {
	URL           string    `json:"url"`
	State         string    `json:"state"`
	ActiveConns   int64     `json:"active_connections"`
	TotalRequests int64     `json:"total_requests"`
	TotalFailures int64     `json:"total_failures"`
	LastChecked   time.Time `json:"last_checked"`
}

// -----------------------------------------------------------------------
// Pool
// -----------------------------------------------------------------------

// Pool holds and manages the full set of known backends.
type Pool struct {
	mu       sync.RWMutex
	backends []*Backend
}

// New creates a Pool from a slice of URL strings.
func New(urls []string) (*Pool, error) {
	p := &Pool{}
	for _, u := range urls {
		b, err := NewBackend(u)
		if err != nil {
			return nil, err
		}
		p.backends = append(p.backends, b)
	}
	return p, nil
}

// All returns a snapshot copy of the full backend slice (healthy + unhealthy).
func (p *Pool) All() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]*Backend, len(p.backends))
	copy(out, p.backends)
	return out
}

// Healthy returns only backends currently marked healthy.
func (p *Pool) Healthy() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []*Backend
	for _, b := range p.backends {
		if b.IsHealthy() {
			out = append(out, b)
		}
	}
	return out
}

// Size returns the total number of backends.
func (p *Pool) Size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.backends)
}

// Stats returns stats snapshots for every backend.
func (p *Pool) Stats() []BackendStats {
	all := p.All()
	stats := make([]BackendStats, len(all))
	for i, b := range all {
		stats[i] = b.Stats()
	}
	return stats
}
