package auth

import (
	"container/list"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// IsRequestHTTPS detects HTTPS directly or via reverse-proxy X-Forwarded-Proto.
func IsRequestHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
	if idx := strings.Index(proto, ","); idx >= 0 {
		proto = strings.TrimSpace(proto[:idx])
	}
	return proto == "https"
}

// SetRefreshCookie writes the rotating HttpOnly Refresh Token cookie scoped to /api/v1/auth.
func SetRefreshCookie(w http.ResponseWriter, r *http.Request, token string, maxAgeSec int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure mirrors IsRequestHTTPS(r) so local HTTP dev works while HTTPS enforces Secure
		Name:     RefreshCookieName,
		Value:    token,
		Path:     RefreshCookiePath,
		HttpOnly: true,
		Secure:   IsRequestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAgeSec,
	})
}

// ClearRefreshCookie expires the Refresh Token cookie (plus legacy mq_session cookie).
func ClearRefreshCookie(w http.ResponseWriter, r *http.Request) {
	secure := IsRequestHTTPS(r)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure mirrors IsRequestHTTPS(r) for cookie expiration
		Name:     RefreshCookieName,
		Value:    "",
		Path:     RefreshCookiePath,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	// Clean up legacy v0.4 mq_session cookie if present.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure mirrors IsRequestHTTPS(r) for legacy cookie expiration
		Name:     "mq_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// CheckTrustedOrigin enforces Origin/Sec-Fetch-Site CSRF defense on cookie-sensitive auth endpoints.
func (s *Service) CheckTrustedOrigin(r *http.Request) bool {
	if r == nil {
		return true
	}
	sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if sfs == "cross-site" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Allow same-origin / non-browser clients without Origin unless explicitly marked cross-site.
		return true
	}
	if strings.EqualFold(origin, "null") {
		return false
	}
	norm := normalizeOrigin(origin)
	if norm == "" {
		return false
	}
	if s.trustedOrigins[norm] {
		return true
	}
	scheme := "http"
	if IsRequestHTTPS(r) {
		scheme = "https"
	}
	reqOrigin := normalizeOrigin(scheme + "://" + r.Host)
	return norm == reqOrigin
}

// AllowLoginRate checks IP sliding-window rate limit for login attempts.
func (s *Service) AllowLoginRate(ip string) (bool, int) {
	return s.loginLimiter.Allow(ip, s.now())
}

// AllowRefreshRate checks IP sliding-window rate limit for refresh attempts.
func (s *Service) AllowRefreshRate(ip string) (bool, int) {
	return s.refreshLimiter.Allow(ip, s.now())
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	switch scheme {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return scheme + "://" + host
}

const (
	rateLimiterMaxBuckets       = 4096
	rateLimiterMaxSweepInterval = 10 * time.Second
)

type rateBucket struct {
	key        string
	timestamps []time.Time
}

// RateLimiter implements a bounded per-key sliding-window rate limiter with O(1) oldest-bucket eviction.
type RateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	maxBuckets int
	lastSweep  time.Time
	buckets    map[string]*list.Element
	order      *list.List
}

// NewRateLimiter creates a per-key sliding window rate limiter capped at 4096 active keys.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		limit:      limit,
		window:     window,
		maxBuckets: rateLimiterMaxBuckets,
		buckets:    make(map[string]*list.Element),
		order:      list.New(),
	}
}

// Allow records an attempt for key and returns (allowed, retryAfterSec).
func (rl *RateLimiter) Allow(key string, now time.Time) (bool, int) {
	if rl == nil || rl.limit <= 0 {
		return true, 0
	}
	if key == "" {
		key = "unknown"
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()

	rl.ensureInitLocked()
	cutoff := now.Add(-rl.window)
	if elem, exists := rl.buckets[key]; exists {
		return rl.allowExistingBucketLocked(elem, now, cutoff)
	}
	rl.evictIfFullLocked(now, cutoff)

	bucket := &rateBucket{
		key:        key,
		timestamps: []time.Time{now},
	}
	rl.buckets[key] = rl.order.PushFront(bucket)
	return true, 0
}

func (rl *RateLimiter) ensureInitLocked() {
	if rl.buckets == nil {
		rl.buckets = make(map[string]*list.Element)
	}
	if rl.order == nil {
		rl.order = list.New()
	}
}

func (rl *RateLimiter) allowExistingBucketLocked(elem *list.Element, now, cutoff time.Time) (bool, int) {
	bucket := elem.Value.(*rateBucket)
	kept := bucket.timestamps[:0]
	for _, ts := range bucket.timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= rl.limit {
		bucket.timestamps = kept
		rl.order.MoveToFront(elem)
		retry := max(int(kept[0].Add(rl.window).Sub(now).Seconds())+1, 1)
		return false, retry
	}
	bucket.timestamps = append(kept, now)
	rl.order.MoveToFront(elem)
	return true, 0
}

func (rl *RateLimiter) evictIfFullLocked(now, cutoff time.Time) {
	maxBuckets := rl.maxBuckets
	if maxBuckets <= 0 {
		maxBuckets = rateLimiterMaxBuckets
	}
	if len(rl.buckets) < maxBuckets {
		return
	}
	rl.sweepExpiredLocked(now, cutoff)
	for len(rl.buckets) >= maxBuckets {
		oldest := rl.order.Back()
		if oldest == nil {
			break
		}
		rl.removeElementLocked(oldest)
	}
}

func (rl *RateLimiter) sweepExpiredLocked(now, cutoff time.Time) {
	sweepInterval := rl.window
	if sweepInterval <= 0 || sweepInterval > rateLimiterMaxSweepInterval {
		sweepInterval = rateLimiterMaxSweepInterval
	}
	if !rl.lastSweep.IsZero() && now.Before(rl.lastSweep.Add(sweepInterval)) {
		return
	}
	rl.lastSweep = now
	for elem := rl.order.Back(); elem != nil; {
		prev := elem.Prev()
		bucket := elem.Value.(*rateBucket)
		if len(bucket.timestamps) == 0 || !bucket.timestamps[len(bucket.timestamps)-1].After(cutoff) {
			rl.removeElementLocked(elem)
		} else {
			break
		}
		elem = prev
	}
}

func (rl *RateLimiter) removeElementLocked(elem *list.Element) {
	bucket := elem.Value.(*rateBucket)
	delete(rl.buckets, bucket.key)
	rl.order.Remove(elem)
}

// FormatRetryAfter formats retry seconds for HTTP Retry-After header.
func FormatRetryAfter(sec int) string {
	if sec < 1 {
		sec = 1
	}
	return strconv.Itoa(sec)
}
