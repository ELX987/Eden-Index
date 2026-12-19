package api

import (
	"bytes"
	"log"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLoginRetryAfterIsIntegerSeconds(t *testing.T) {
	h := newTestServer(t, "")
	for i := 0; i < loginMaxFails; i++ {
		post(h, "/api/v1/admin/login", `{"username":"admin","password":"wrong"}`, nil)
	}
	rec := post(h, "/api/v1/admin/login", `{"username":"admin","password":"correct horse"}`, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	ra := rec.Header().Get("Retry-After")
	secs, err := strconv.Atoi(ra)
	if err != nil {
		t.Fatalf("Retry-After = %q, want integer delta-seconds: %v", ra, err)
	}
	if secs <= 0 || secs > int(loginLockout.Seconds()) {
		t.Fatalf("Retry-After = %d seconds, want in (0, %d]", secs, int(loginLockout.Seconds()))
	}
}

func TestLoginFailureMapExpiresAndIsBounded(t *testing.T) {
	a := newAdminAuth("admin", "pw", "")
	now := time.Now()
	a.mu.Lock()
	a.fails["expired"] = &loginFails{n: 1, last: now.Add(-loginFailTTL - time.Minute)}
	a.mu.Unlock()
	if locked, _ := a.locked("expired"); locked {
		t.Fatal("expired entry still locked")
	}
	a.mu.Lock()
	_, exists := a.fails["expired"]
	a.mu.Unlock()
	if exists {
		t.Fatal("expired login failure entry was not swept")
	}
	for i := 0; i < maxLoginFailIPs+100; i++ {
		a.recordFail("10.0." + strconv.Itoa(i/256) + "." + strconv.Itoa(i%256))
	}
	a.mu.Lock()
	n := len(a.fails)
	a.mu.Unlock()
	if n > maxLoginFailIPs {
		t.Fatalf("failure map size = %d, cap = %d", n, maxLoginFailIPs)
	}
}

func TestTruncateForLogMultibyteAndInjection(t *testing.T) {
	got := TruncateForLog("admin\nINFO forged\r\x00")
	if strings.ContainsAny(got, "\n\r\x00") {
		t.Fatalf("control characters survived: %q", got)
	}
	if !strings.Contains(got, "?") {
		t.Fatalf("expected replacement marker: %q", got)
	}
	long := strings.Repeat("é", 60)
	out := TruncateForLog(long)
	if !utf8.ValidString(out) {
		t.Fatalf("truncated log value is not valid UTF-8: %q", out)
	}
	if !strings.HasSuffix(out, "…") {
		t.Fatalf("expected ellipsis: %q", out)
	}
}

func TestLoginFailureLogSanitizesInjectedUsername(t *testing.T) {
	h := newTestServer(t, "")
	var buf bytes.Buffer
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	}()
	rec := post(h, "/api/v1/admin/login", `{"username":"evil\nINFO forged","password":"wrong"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login status = %d", rec.Code)
	}
	out := buf.String()
	if strings.Contains(out, "\nINFO forged") {
		t.Fatalf("injected log line was not sanitized: %q", out)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("log output is not valid UTF-8: %q", out)
	}
}

func TestAdminTokenIsExemptFromCSRFOriginCheck(t *testing.T) {
	h := newTestServer(t, "secret-token")
	rec := post(h, "/api/v1/tracked", `{"type_id":34}`, map[string]string{
		"Origin":        "https://evil.example",
		"X-Admin-Token": "secret-token",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("token-authenticated cross-origin POST = %d %s, want 200", rec.Code, rec.Body.String())
	}
}
