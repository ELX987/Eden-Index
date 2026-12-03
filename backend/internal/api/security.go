package api

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Client identity

// clientIP returns the caller's address. X-Forwarded-For is only honoured when
// EDEN_TRUST_PROXY is set, otherwise any client could spoof it to dodge rate
// limits. With a proxy, the right-most entry is the one the proxy itself saw.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(ip) != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// isHTTPS reports whether the client connection is TLS (directly or at a
// trusted proxy), which decides the Secure cookie flag and HSTS.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ---------------------------------------------------------------------------
// Security headers

// contentSecurityPolicy allows only same-origin scripts, styles (inline styles
// are needed by the charting library) and item/character images from CCP's
// image server.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: https://images.evetech.net; connect-src 'self'; font-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			if h.Get("Cache-Control") == "" {
				h.Set("Cache-Control", "no-store")
			}
		} else {
			h.Set("Content-Security-Policy", contentSecurityPolicy)
		}
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// Rate limiting

// ipLimiter is a per-client token bucket. Buckets idle for 10 minutes are
// forgotten so the map cannot grow without bound.
type ipLimiter struct {
	rate  float64
	burst float64

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newIPLimiter(rate float64, burst int) *ipLimiter {
	return &ipLimiter{rate: rate, burst: float64(max(burst, 1)), buckets: map[string]*bucket{}, swept: time.Now()}
}

// allow takes cost tokens from key's bucket and reports whether it had them,
// plus how long until it would.
func (l *ipLimiter) allow(key string, cost float64) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < cost {
		wait := time.Duration((cost - b.tokens) / l.rate * float64(time.Second))
		return false, wait
	}
	b.tokens -= cost
	return true, 0
}

// requestCost weighs endpoints by how much work they cause: anything that can
// queue ESI calls or scan large tables costs more than a cached lookup.
func requestCost(r *http.Request) float64 {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/appraisal"):
		return 5
	case strings.HasSuffix(p, "/arbitrage"), strings.HasSuffix(p, "/heatmap"), strings.HasSuffix(p, "/compare"),
		strings.HasSuffix(p, "/history"), strings.Contains(p, "/contracts/opportunities"):
		return 3
	case strings.HasSuffix(p, "/admin/login"):
		return 10
	}
	return 1
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	if s.cfg.RateLimit <= 0 {
		return next
	}
	if s.limiter == nil {
		s.limiter = newIPLimiter(s.cfg.RateLimit, s.cfg.RateBurst)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		// Signed-in admins are not throttled by the public limits.
		if s.isAdmin(r) {
			next.ServeHTTP(w, r)
			return
		}
		ok, wait := s.limiter.allow(s.clientIP(r), requestCost(r))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			writeErr(w, http.StatusTooManyRequests, "rate limit exceeded, slow down")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// Concurrency limiting

// concurrency caps simultaneous API requests. If the server is saturated it
// waits up to two seconds for a slot and then returns 429 with Retry-After,
// which lets the client back off rather than piling requests onto a database
// that cannot serve them. Health is exempt so monitors keep working.
func (s *Server) concurrency(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		select {
		case s.inflight <- struct{}{}:
			defer func() { <-s.inflight }()
			next.ServeHTTP(w, r)
		default:
			select {
			case s.inflight <- struct{}{}:
				defer func() { <-s.inflight }()
				next.ServeHTTP(w, r)
			case <-time.After(2 * time.Second):
				w.Header().Set("Retry-After", "2")
				writeErr(w, http.StatusTooManyRequests, "server busy; retry shortly")
			}
		}
	})
}

// ---------------------------------------------------------------------------
// CORS

// cors only answers cross-origin requests from EDEN_CORS_ORIGIN. The bundled
// frontend is same-origin and needs no CORS at all. Credentials (the admin
// cookie) are never allowed cross-origin.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && s.cfg.CORSOrigin != "" {
			origin := r.Header.Get("Origin")
			if s.cfg.CORSOrigin == "*" || origin == s.cfg.CORSOrigin {
				w.Header().Set("Access-Control-Allow-Origin", s.cfg.CORSOrigin)
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Admin-Token")
				w.Header().Add("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects state-changing requests from other sites (CSRF). Browsers
// always send Origin on cross-site POST/DELETE; Sec-Fetch-Site is checked too
// where available. Non-browser clients (curl, scripts) send neither.
func (s *Server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	return origin == "http://"+r.Host || origin == "https://"+r.Host
}
