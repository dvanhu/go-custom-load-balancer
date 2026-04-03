// Package metrics provides lightweight, lock-free request counters that
// can be exposed over HTTP without an external dependency.
package metrics

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/loadbalancer/internal/pool"
)

// Counters holds global load-balancer counters.
type Counters struct {
	TotalRequests   int64
	SuccessRequests int64
	FailedRequests  int64
	RetryAttempts   int64
	// Total latency in microseconds (divide by TotalRequests for avg).
	TotalLatencyUs int64

	startTime time.Time
}

// Global is the singleton metrics store.
var Global = &Counters{startTime: time.Now()}

func (c *Counters) IncTotal()   { atomic.AddInt64(&c.TotalRequests, 1) }
func (c *Counters) IncSuccess() { atomic.AddInt64(&c.SuccessRequests, 1) }
func (c *Counters) IncFailed()  { atomic.AddInt64(&c.FailedRequests, 1) }
func (c *Counters) IncRetry()   { atomic.AddInt64(&c.RetryAttempts, 1) }
func (c *Counters) AddLatency(d time.Duration) {
	atomic.AddInt64(&c.TotalLatencyUs, d.Microseconds())
}

// Snapshot returns an immutable snapshot of current metrics.
func (c *Counters) Snapshot(p *pool.Pool) Snapshot {
	total := atomic.LoadInt64(&c.TotalRequests)
	var avgLatencyMs float64
	if total > 0 {
		avgLatencyMs = float64(atomic.LoadInt64(&c.TotalLatencyUs)) /
			float64(total) / 1000.0
	}
	return Snapshot{
		UptimeSeconds:    time.Since(c.startTime).Seconds(),
		TotalRequests:    total,
		SuccessRequests:  atomic.LoadInt64(&c.SuccessRequests),
		FailedRequests:   atomic.LoadInt64(&c.FailedRequests),
		RetryAttempts:    atomic.LoadInt64(&c.RetryAttempts),
		AvgLatencyMs:     avgLatencyMs,
		Backends:         p.Stats(),
		HealthyBackends:  len(p.Healthy()),
		TotalBackends:    p.Size(),
	}
}

// Snapshot is a JSON-serialisable metrics report.
type Snapshot struct {
	UptimeSeconds   float64             `json:"uptime_seconds"`
	TotalRequests   int64               `json:"total_requests"`
	SuccessRequests int64               `json:"success_requests"`
	FailedRequests  int64               `json:"failed_requests"`
	RetryAttempts   int64               `json:"retry_attempts"`
	AvgLatencyMs    float64             `json:"avg_latency_ms"`
	HealthyBackends int                 `json:"healthy_backends"`
	TotalBackends   int                 `json:"total_backends"`
	Backends        []pool.BackendStats `json:"backends"`
}

// Handler returns an http.HandlerFunc that serves metrics as JSON.
func Handler(p *pool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		snap := Global.Snapshot(p)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	}
}
