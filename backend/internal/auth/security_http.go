package auth

import (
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
	if norm == reqOrigin {
		return true
	}
	// Also permit matching host regardless of http/https behind TLS-terminating local proxies if host matches exactly.
	if u, err := url.Parse(norm); err == nil && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return false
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

// RateLimiter implements a lightweight per-key sliding-window rate limiter.
type RateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string][]time.Time
}

// NewRateLimiter creates a per-key sliding window rate limiter.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		limit:   limit,
		window:  window,
		buckets: make(map[string][]time.Time),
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

	cutoff := now.Add(-rl.window)
	prev := rl.buckets[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= rl.limit {
		rl.buckets[key] = kept
		retry := int(kept[0].Add(rl.window).Sub(now).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	rl.buckets[key] = append(kept, now)
	// Periodically cap map growth.
	if len(rl.buckets) > 2048 {
		for k, v := range rl.buckets {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(rl.buckets, k)
			}
		}
	}
	return true, 0
}

// FormatRetryAfter formats retry seconds for HTTP Retry-After header.
func FormatRetryAfter(sec int) string {
	if sec < 1 {
		sec = 1
	}
	return strconv.Itoa(sec)
}
