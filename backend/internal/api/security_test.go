package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func post(h http.Handler, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAdminFailsClosedWithoutCredentials(t *testing.T) {
	h := newTestServer(t, "")
	for _, p := range []string{"/api/v1/admin/status", "/api/v1/admin/logs", "/api/v1/alerts"} {
		if rec := get(t, h, p); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s -> %d, want 401", p, rec.Code)
		}
	}
	if rec := post(h, "/api/v1/admin/jobs/snapshots/run", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("run job without login -> %d", rec.Code)
	}
}

func TestAdminLoginSession(t *testing.T) {
	h := newTestServer(t, "")
	if rec := post(h, "/api/v1/admin/login", `{"username":"admin","password":"wrong"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad password -> %d", rec.Code)
	}
	rec := post(h, "/api/v1/admin/login", `{"username":"admin","password":"correct horse"}`, nil)
	if rec.Code != 200 {
		t.Fatalf("login -> %d %s", rec.Code, rec.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie missing or not hardened: %+v", cookie)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/status", nil)
	req.AddCookie(cookie)
	st := httptest.NewRecorder()
	h.ServeHTTP(st, req)
	if st.Code != 200 || !json.Valid(st.Body.Bytes()) {
		t.Fatalf("admin status with session -> %d", st.Code)
	}
	// A cross-site POST carrying the cookie is rejected (CSRF).
	if r := post(h, "/api/v1/tracked", `{"type_id":34}`, map[string]string{"Origin": "https://evil.example"}, cookie); r.Code != http.StatusForbidden {
		t.Fatalf("cross-site admin POST -> %d, want 403", r.Code)
	}
	if r := post(h, "/api/v1/tracked", `{"type_id":34}`, map[string]string{"Origin": "http://example.com"}, cookie); r.Code != 200 {
		t.Fatalf("same-origin admin POST -> %d %s", r.Code, r.Body.String())
	}
	post(h, "/api/v1/admin/logout", "", nil, cookie)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/admin/status", nil)
	req.AddCookie(cookie)
	st = httptest.NewRecorder()
	h.ServeHTTP(st, req)
	if st.Code != http.StatusUnauthorized {
		t.Fatalf("session still valid after logout: %d", st.Code)
	}
}

func TestLoginLockout(t *testing.T) {
	h := newTestServer(t, "")
	for i := 0; i < loginMaxFails; i++ {
		post(h, "/api/v1/admin/login", `{"username":"admin","password":"nope"}`, nil)
	}
	if rec := post(h, "/api/v1/admin/login", `{"username":"admin","password":"correct horse"}`, nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected lockout after %d failures, got %d", loginMaxFails, rec.Code)
	}
}

func TestPublicStatusHidesInternals(t *testing.T) {
	h := newTestServer(t, "")
	body := get(t, h, "/api/v1/status").Body.String()
	for _, k := range []string{"recent_errors", "recent_runs", `"esi"`, "resources"} {
		if strings.Contains(body, k) {
			t.Errorf("public status exposes %s", k)
		}
	}
}

func TestSecurityHeadersAndRateLimit(t *testing.T) {
	h := newTestServer(t, "")
	rec := get(t, h, "/api/v1/regions")
	for _, k := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy"} {
		if rec.Header().Get(k) == "" {
			t.Errorf("missing %s", k)
		}
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("CORS should be off by default")
	}
	limited := false
	for i := 0; i < 400; i++ {
		if get(t, h, "/api/v1/regions").Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("rate limiter never engaged")
	}
}

func TestParseTypeList(t *testing.T) {
	ids, names := ParseTypeList("type_id,name\n34,Tritanium\n,Pyerite\n")
	if len(ids) != 1 || ids[0] != 34 || len(names) != 1 || names[0] != "Pyerite" {
		t.Fatalf("header csv: %v %v", ids, names)
	}
	ids, names = ParseTypeList("Tritanium\n35\n\"Large Skill Injector\"\n")
	if len(ids) != 1 || len(names) != 2 {
		t.Fatalf("plain list: %v %v", ids, names)
	}
}

func TestResolveAndCustomIndex(t *testing.T) {
	h := newTestServer(t, "")
	rec := post(h, "/api/v1/types/resolve", `{"text":"Tritanium\nNot An Item"}`, nil)
	var res struct {
		Types []struct {
			TypeID int `json:"type_id"`
		} `json:"types"`
		Unknown []string `json:"unknown"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || len(res.Types) != 1 || res.Types[0].TypeID != 34 || len(res.Unknown) != 1 {
		t.Fatalf("resolve -> %d %s", rec.Code, rec.Body.String())
	}
	var idx struct {
		BasketSize int `json:"basket_size"`
	}
	_ = json.Unmarshal(get(t, h, "/api/v1/index?types=34,34").Body.Bytes(), &idx)
	if idx.BasketSize != 1 {
		t.Fatalf("custom basket size %d", idx.BasketSize)
	}
}

func TestRegionTrade(t *testing.T) {
	h := newTestServer(t, "")
	var res struct {
		Total struct {
			ISK   float64 `json:"isk"`
			Units int64   `json:"units"`
			M3    float64 `json:"m3"`
		} `json:"total"`
	}
	rec := get(t, h, "/api/v1/regions/trade?period=week")
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// Seed: 10 Tritanium at 4 ISK, 0.01 m³ each.
	if res.Total.ISK != 40 || res.Total.Units != 10 || res.Total.M3 < 0.099 || res.Total.M3 > 0.101 {
		t.Fatalf("totals %+v", res.Total)
	}
	for _, p := range []string{"/api/v1/economics/summary", "/api/v1/economics/series?dataset=money_supply&bucket=month&agg=last"} {
		if r := get(t, h, p); r.Code != 200 || !json.Valid(r.Body.Bytes()) {
			t.Errorf("%s -> %d", p, r.Code)
		}
	}
	if r := get(t, h, "/api/v1/economics/series?dataset=users"); r.Code != 400 {
		t.Errorf("unknown dataset -> %d", r.Code)
	}
}
