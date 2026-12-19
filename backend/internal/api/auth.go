package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"eden-index/internal/textutil"
)

// Admin authentication: a username/password login (EDEN_ADMIN_USER /
// EDEN_ADMIN_PASSWORD) that issues an HttpOnly session cookie, plus the
// optional static EDEN_ADMIN_TOKEN for scripts. Sessions live in memory, so a
// restart signs everyone out.

const (
	sessionCookie = "eden_admin"
	sessionTTL    = 12 * time.Hour
	maxSessions   = 64

	loginMaxFails   = 5                // failures per client before lockout
	loginLockout    = 15 * time.Minute // lockout duration
	loginFailTTL    = time.Hour        // forget per-IP failure state after this idle time
	maxLoginFailIPs = 2048             // hard cap on tracked client IPs (memory bound)
)

type adminAuth struct {
	user     string
	password string
	token    string

	mu        sync.Mutex
	sessions  map[string]time.Time // session id -> expiry
	fails     map[string]*loginFails
	failSwept time.Time
}

type loginFails struct {
	n     int
	until time.Time
	last  time.Time
}

func newAdminAuth(user, password, token string) *adminAuth {
	a := &adminAuth{user: user, password: password, token: token, sessions: map[string]time.Time{}, fails: map[string]*loginFails{}}
	if a.user == "" {
		a.user = "admin"
	}
	if a.password == "" {
		// Never leave the admin panel open: generate a one-off password that
		// only someone with access to the server log can see.
		a.password = randomString(18)
		log.Printf("EDEN_ADMIN_PASSWORD is not set; generated admin password for user %q: %s", a.user, a.password)
	}
	return a
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// equal compares secrets in constant time regardless of their lengths.
func equal(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func (a *adminAuth) validSession(id string) bool {
	if id == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[id]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(a.sessions, id)
		return false
	}
	return true
}

func (a *adminAuth) newSession() (string, time.Time) {
	id := randomString(32)
	exp := time.Now().Add(sessionTTL)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, e := range a.sessions {
		if now.After(e) {
			delete(a.sessions, k)
		}
	}
	// Bound memory: drop the session closest to expiry when full.
	for len(a.sessions) >= maxSessions {
		var oldest string
		var oe time.Time
		for k, e := range a.sessions {
			if oldest == "" || e.Before(oe) {
				oldest, oe = k, e
			}
		}
		delete(a.sessions, oldest)
	}
	a.sessions[id] = exp
	return id, exp
}

func (a *adminAuth) endSession(id string) {
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
}

// sweepFailsLocked expires idle per-IP failure entries and evicts the oldest
// entry if the map is full. Callers must hold a.mu.
func (a *adminAuth) sweepFailsLocked(now time.Time) {
	if now.Sub(a.failSwept) < time.Minute && len(a.fails) < maxLoginFailIPs {
		return
	}
	for k, f := range a.fails {
		if now.Sub(f.last) > loginFailTTL {
			delete(a.fails, k)
		}
	}
	a.failSwept = now
	for len(a.fails) >= maxLoginFailIPs {
		var oldest string
		var oldestLast time.Time
		for k, f := range a.fails {
			if oldest == "" || f.last.Before(oldestLast) {
				oldest, oldestLast = k, f.last
			}
		}
		delete(a.fails, oldest)
	}
}

// locked reports whether ip is in a login lockout.
func (a *adminAuth) locked(ip string) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweepFailsLocked(time.Now())
	f := a.fails[ip]
	if f == nil {
		return false, 0
	}
	if d := time.Until(f.until); d > 0 {
		return true, d
	}
	return false, 0
}

func (a *adminAuth) recordFail(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fails == nil {
		a.fails = map[string]*loginFails{}
	}
	now := time.Now()
	a.sweepFailsLocked(now)
	f := a.fails[ip]
	if f == nil || now.Sub(f.last) > loginLockout {
		f = &loginFails{}
		a.fails[ip] = f
	}
	f.n++
	f.last = now
	if f.n >= loginMaxFails {
		f.until = now.Add(loginLockout)
		f.n = 0
	}
}

func (a *adminAuth) clearFails(ip string) {
	a.mu.Lock()
	delete(a.fails, ip)
	a.mu.Unlock()
}

// isAdmin reports whether the request carries a valid admin session cookie or
// the static admin token.
func (s *Server) isAdmin(r *http.Request) bool {
	if c, err := r.Cookie(sessionCookie); err == nil && s.auth.validSession(c.Value) {
		return true
	}
	return s.tokenAuth(r)
}

func (s *Server) tokenAuth(r *http.Request) bool {
	if s.auth.token == "" {
		return false
	}
	tok := r.Header.Get("X-Admin-Token")
	if tok == "" {
		tok, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	return tok != "" && equal(tok, s.auth.token)
}

// admin guards an endpoint: it needs an admin session or the admin token.
// Cookie-authenticated state changes must also come from this site (CSRF).
// Requests authenticated with the static X-Admin-Token / Authorization Bearer
// token are exempt from the Origin check: browsers do not attach that header
// automatically, so cross-site pages cannot forge a token-authenticated
// request without already knowing the secret token.
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			writeErr(w, http.StatusUnauthorized, "admin login required")
			return
		}
		if r.Method != http.MethodGet && !s.tokenAuth(r) && !s.sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "cross-site request rejected")
			return
		}
		h(w, r)
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, exp time.Time) {
	c := &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/api/",
		HttpOnly: true,
		Secure:   s.isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	}
	if value == "" {
		c.MaxAge = -1
	} else {
		c.Expires = exp
	}
	http.SetCookie(w, c)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "cross-site request rejected")
		return
	}
	ip := s.clientIP(r)
	if locked, d := s.auth.locked(ip); locked {
		secs := int(math.Ceil(d.Seconds()))
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeErr(w, http.StatusTooManyRequests, "too many failed logins, try again later")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be {\"username\": \"...\", \"password\": \"...\"}")
		return
	}
	// Evaluate both comparisons so timing doesn't reveal which one failed.
	userOK := equal(body.Username, s.auth.user)
	passOK := equal(body.Password, s.auth.password)
	if !userOK || !passOK {
		s.auth.recordFail(ip)
		log.Printf("admin login failed for %q from %s", TruncateForLog(body.Username), ip)
		time.Sleep(400 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.auth.clearFails(ip)
	id, exp := s.auth.newSession()
	s.setSessionCookie(w, r, id, exp)
	log.Printf("admin login from %s", ip)
	writeJSON(w, 200, map[string]any{"admin": true, "user": s.auth.user, "expires": exp.UTC().Format(time.RFC3339)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.auth.endSession(c.Value)
	}
	s.setSessionCookie(w, r, "", time.Time{})
	writeJSON(w, 200, map[string]any{"admin": false})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	ok := s.isAdmin(r)
	resp := map[string]any{"admin": ok}
	if ok {
		resp["user"] = s.auth.user
	}
	writeJSON(w, 200, resp)
}

// TruncateForLog keeps attacker-supplied strings short, on one line, and
// valid UTF-8 when truncated.
func TruncateForLog(v string) string {
	return textutil.SanitizeLog(v, 40)
}
