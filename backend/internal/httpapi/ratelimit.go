package httpapi

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

type rateBucket struct {
	windowStart time.Time
	count       int
}

// ipRateLimiter is a bounded per-client-IP fixed-window rate limiter.
type ipRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	buckets map[string]*rateBucket
	now     func() time.Time
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	if limit <= 0 {
		limit = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	return &ipRateLimiter{
		limit:   limit,
		window:  window,
		maxKeys: 100_000,
		buckets: make(map[string]*rateBucket),
		now:     time.Now,
	}
}

func (l *ipRateLimiter) allow(key string) (bool, int) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= l.maxKeys {
		l.evictLocked(now)
	}
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) >= l.window {
		l.buckets[key] = &rateBucket{windowStart: now, count: 1}
		return true, 0
	}
	b.count++
	if b.count > l.limit {
		rem := b.windowStart.Add(l.window).Sub(now).Seconds()
		secs := int(math.Ceil(rem))
		if secs < 1 {
			secs = 1
		}
		return false, secs
	}
	return true, 0
}

func (l *ipRateLimiter) evictLocked(now time.Time) {
	// First remove expired windows.
	for k, b := range l.buckets {
		if now.Sub(b.windowStart) >= l.window {
			delete(l.buckets, k)
		}
	}
	// If still at capacity, evict oldest ~10% of buckets.
	if len(l.buckets) >= l.maxKeys {
		type entry struct {
			k string
			t time.Time
		}
		all := make([]entry, 0, len(l.buckets))
		for k, b := range l.buckets {
			all = append(all, entry{k: k, t: b.windowStart})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
		evictCount := l.maxKeys / 10
		if evictCount < 1 {
			evictCount = 1
		}
		if evictCount > len(all) {
			evictCount = len(all)
		}
		for i := 0; i < evictCount; i++ {
			delete(l.buckets, all[i].k)
		}
	}
}

func (s *Server) getRateLimiter() *ipRateLimiter {
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	if s.limiter == nil {
		limit := s.Config.AuthRateLimitPerMin
		if limit <= 0 {
			limit = 60
		}
		s.limiter = newIPRateLimiter(limit, time.Minute)
	}
	return s.limiter
}

func (s *Server) authRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r, s.Config.TrustedProxy)
		ok, retryAfter := s.getRateLimiter().allow(ip)
		if !ok {
			if retryAfter < 1 {
				retryAfter = 60
			}
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeError(w, http.StatusTooManyRequests, "too_many_requests", "rate limit exceeded, please try again later")
			return
		}
		next.ServeHTTP(w, r)
	})
}
