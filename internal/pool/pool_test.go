package pool_test

import (
	"testing"

	"github.com/loadbalancer/internal/pool"
)

func TestNewBackendParsesURL(t *testing.T) {
	b, err := pool.NewBackend("http://localhost:3001")
	if err != nil {
		t.Fatal(err)
	}
	if b.URL.Host != "localhost:3001" {
		t.Errorf("unexpected host: %s", b.URL.Host)
	}
	if !b.IsHealthy() {
		t.Error("new backend should be healthy by default")
	}
}

func TestNewBackendRejectsInvalidURL(t *testing.T) {
	_, err := pool.NewBackend("://bad url")
	if err == nil {
		t.Error("expected error for invalid URL")
	}
}

func TestSetHealthy(t *testing.T) {
	b, _ := pool.NewBackend("http://localhost:3001")
	b.SetHealthy(false)
	if b.IsHealthy() {
		t.Error("backend should be unhealthy after SetHealthy(false)")
	}
	b.SetHealthy(true)
	if !b.IsHealthy() {
		t.Error("backend should be healthy after SetHealthy(true)")
	}
}

func TestRecordCheckResultThreshold(t *testing.T) {
	b, _ := pool.NewBackend("http://localhost:3001")
	b.SetHealthy(true)

	// Two failures should trigger markDown (threshold=2).
	markUp, markDown := b.RecordCheckResult(false, 2, 2)
	if markUp || markDown {
		t.Error("first failure should not cross threshold")
	}

	markUp, markDown = b.RecordCheckResult(false, 2, 2)
	if markUp || !markDown {
		t.Errorf("second failure should trigger markDown; got markUp=%v markDown=%v", markUp, markDown)
	}

	// Counters reset; two successes should trigger markUp.
	markUp, markDown = b.RecordCheckResult(true, 2, 2)
	if markUp || markDown {
		t.Error("first success should not cross threshold")
	}
	markUp, markDown = b.RecordCheckResult(true, 2, 2)
	if !markUp || markDown {
		t.Errorf("second success should trigger markUp; got markUp=%v markDown=%v", markUp, markDown)
	}
}

func TestActiveConnections(t *testing.T) {
	b, _ := pool.NewBackend("http://localhost:3001")
	if b.ActiveConns() != 0 {
		t.Error("new backend should have 0 active conns")
	}
	b.IncrConnections()
	b.IncrConnections()
	if b.ActiveConns() != 2 {
		t.Errorf("expected 2 active conns, got %d", b.ActiveConns())
	}
	b.DecrConnections()
	if b.ActiveConns() != 1 {
		t.Errorf("expected 1 active conn after decr, got %d", b.ActiveConns())
	}
}

func TestPoolHealthyFilters(t *testing.T) {
	p, err := pool.New([]string{
		"http://localhost:3001",
		"http://localhost:3002",
		"http://localhost:3003",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(p.Healthy()) != 3 {
		t.Errorf("all 3 should be healthy initially, got %d", len(p.Healthy()))
	}

	// Mark one unhealthy.
	all := p.All()
	all[1].SetHealthy(false)

	if len(p.Healthy()) != 2 {
		t.Errorf("expected 2 healthy after marking one down, got %d", len(p.Healthy()))
	}
}

func TestPoolStats(t *testing.T) {
	p, _ := pool.New([]string{"http://localhost:3001"})
	stats := p.Stats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].State != "healthy" {
		t.Errorf("expected healthy state, got %s", stats[0].State)
	}
}
