package middleware

import (
	"sync"
	"time"
)

// bucket is a simple token-bucket for one IP.
type bucket struct {
	tokens     float64
	maxTokens  float64
	refillRate float64 // tokens per nanosecond
	lastRefill time.Time
	mu         sync.Mutex
}

func newBucket(maxRPS int) *bucket {
	return &bucket{
		tokens:     float64(maxRPS),
		maxTokens:  float64(maxRPS),
		refillRate: float64(maxRPS) / float64(time.Second),
		lastRefill: time.Now(),
	}
}

func (b *bucket) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	elapsed := now.Sub(b.lastRefill)
	b.tokens += elapsed.Seconds() * b.maxTokens
	if b.tokens > b.maxTokens {
		b.tokens = b.maxTokens
	}
	b.lastRefill = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// ipLimiter manages per-IP buckets with periodic eviction of stale entries.
type ipLimiter struct {
	mu      sync.RWMutex
	buckets map[string]*bucket
	maxRPS  int
}

func newIPLimiter(maxRPS int) *ipLimiter {
	l := &ipLimiter{
		buckets: make(map[string]*bucket),
		maxRPS:  maxRPS,
	}
	// Evict IPs that haven't sent a request in 5 minutes.
	go l.evict(5 * time.Minute)
	return l
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.RLock()
	b, ok := l.buckets[ip]
	l.mu.RUnlock()
	if !ok {
		l.mu.Lock()
		// Double-check after acquiring write lock.
		if b, ok = l.buckets[ip]; !ok {
			b = newBucket(l.maxRPS)
			l.buckets[ip] = b
		}
		l.mu.Unlock()
	}
	return b.allow()
}

func (l *ipLimiter) evict(ttl time.Duration) {
	ticker := time.NewTicker(ttl / 2)
	defer ticker.Stop()
	for range ticker.C {
		cutoff := time.Now().Add(-ttl)
		l.mu.Lock()
		for ip, b := range l.buckets {
			b.mu.Lock()
			stale := b.lastRefill.Before(cutoff)
			b.mu.Unlock()
			if stale {
				delete(l.buckets, ip)
			}
		}
		l.mu.Unlock()
	}
}
