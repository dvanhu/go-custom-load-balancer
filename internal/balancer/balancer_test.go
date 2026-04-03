package balancer_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/loadbalancer/internal/balancer"
	"github.com/loadbalancer/internal/pool"
)

// makeBackends creates n mock healthy backends.
func makeBackends(t *testing.T, n int) []*pool.Backend {
	t.Helper()
	urls := []string{
		"http://localhost:3001",
		"http://localhost:3002",
		"http://localhost:3003",
		"http://localhost:3004",
	}
	var backends []*pool.Backend
	for i := 0; i < n; i++ {
		b, err := pool.NewBackend(urls[i%len(urls)])
		if err != nil {
			t.Fatal(err)
		}
		backends = append(backends, b)
	}
	return backends
}

func TestRoundRobinDistribution(t *testing.T) {
	rr := balancer.NewRoundRobin()
	backends := makeBackends(t, 3)
	r := httptest.NewRequest(http.MethodGet, "/", nil)

	counts := map[string]int{}
	const total = 99
	for i := 0; i < total; i++ {
		b := rr.Next(backends, r)
		if b == nil {
			t.Fatal("got nil backend")
		}
		counts[b.URL.String()]++
	}
	// Each backend should get exactly total/3 requests.
	expected := total / len(backends)
	for _, c := range counts {
		if c != expected {
			t.Errorf("expected %d requests per backend, got %d", expected, c)
		}
	}
}

func TestRoundRobinEmpty(t *testing.T) {
	rr := balancer.NewRoundRobin()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if got := rr.Next(nil, r); got != nil {
		t.Errorf("expected nil for empty backends, got %v", got)
	}
}

func TestLeastConnPicksIdle(t *testing.T) {
	lc := balancer.NewLeastConn()
	backends := makeBackends(t, 3)
	r := httptest.NewRequest(http.MethodGet, "/", nil)

	// Simulate load on backends 0 and 1.
	backends[0].IncrConnections()
	backends[0].IncrConnections()
	backends[1].IncrConnections()

	// Backend 2 has 0 conns — should always be picked.
	for i := 0; i < 10; i++ {
		b := lc.Next(backends, r)
		if b != backends[2] {
			t.Errorf("expected backend[2] (0 conns), got %s", b.URL)
		}
	}
}

func TestIPHashConsistency(t *testing.T) {
	ih := balancer.NewIPHash()
	backends := makeBackends(t, 3)

	// Same IP should always land on the same backend.
	r1 := httptest.NewRequest(http.MethodGet, "/", nil)
	r1.RemoteAddr = "192.168.1.100:12345"

	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.RemoteAddr = "192.168.1.100:99999"

	first := ih.Next(backends, r1)
	for i := 0; i < 20; i++ {
		b := ih.Next(backends, r2)
		if b != first {
			t.Errorf("ip_hash inconsistency: got %s, want %s", b.URL, first.URL)
		}
	}
}

func TestIPHashDifferentIPs(t *testing.T) {
	ih := balancer.NewIPHash()
	backends := makeBackends(t, 3)

	ips := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "172.16.0.1", "192.168.0.1"}
	seen := map[string]bool{}
	for _, ip := range ips {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = ip + ":1234"
		b := ih.Next(backends, r)
		seen[b.URL.String()] = true
	}
	// With 5 different IPs across 3 backends we expect >1 backend to be used.
	if len(seen) < 2 {
		t.Errorf("ip_hash should spread load: only used %d backends", len(seen))
	}
}

func TestBalancerFactory(t *testing.T) {
	cases := []struct {
		algo    string
		wantErr bool
	}{
		{"round_robin", false},
		{"least_conn", false},
		{"ip_hash", false},
		{"", false},
		{"unknown", true},
	}
	for _, tc := range cases {
		_, err := balancer.New(tc.algo)
		if (err != nil) != tc.wantErr {
			t.Errorf("New(%q) error=%v, wantErr=%v", tc.algo, err, tc.wantErr)
		}
	}
}
