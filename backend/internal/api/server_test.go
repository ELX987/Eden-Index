package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eden-index/internal/config"
	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

func f(v float64) *float64 { return &v }

// newTestServer builds an API server over a small seeded SQLite database.
// The ESI client points at an unroutable address; no handler under test
// should need it except the cached Tranquility status, which tolerates errors.
func newTestServer(t *testing.T, token string) http.Handler {
	t.Helper()
	h, _ := newTestServerDB(t, token)
	return h
}

func newTestServerDB(t *testing.T, token string) (http.Handler, *service.Database) {
	t.Helper()
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_ = db.UpsertRegion(ctx, service.Region{RegionID: 10000002, Name: "The Forge", SpaceClass: "Empire"})
	_ = db.UpsertRegion(ctx, service.Region{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"})
	g := 1857
	_ = db.UpsertMarketGroups(ctx, []service.MarketGroup{{MarketGroupID: g, Name: "Minerals", HasTypes: true}})
	_ = db.UpsertTypeNames(ctx, []service.Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &g}})
	day := time.Now().UTC().Format("2006-01-02")
	_ = db.ReplaceSnapshot(ctx, 10000002, day, []service.Snapshot{{TypeID: 34, SellMin: f(3.9), SellP5: f(4), BuyMax: f(3.8), BuyP5: f(3.7), SellVolume: 1000, BuyVolume: 1000}})
	_ = db.ReplaceSnapshot(ctx, 10000043, day, []service.Snapshot{{TypeID: 34, SellMin: f(4.4), SellP5: f(4.5), BuyMax: f(4.6), BuyP5: f(4.6), SellVolume: 1000, BuyVolume: 1000}})
	_ = db.SetRegionSnapshotMeta(ctx, 10000002, day, 1, 1)
	_ = db.SetRegionSnapshotMeta(ctx, 10000043, day, 1, 1)
	_ = db.ReplaceSnapshot(ctx, service.ReferenceHub, day, []service.Snapshot{{TypeID: 34, SellMin: f(3.95), SellP5: f(4), BuyMax: f(3.8), SellVolume: 1000}})
	_ = db.ReplaceHistory(ctx, 10000002, 34, []service.HistoryRow{{Day: day, Average: 4, Highest: 4, Lowest: 4, Volume: 10}})
	_ = db.TrackType(ctx, 34, "default")
	pv := 0.01
	_ = db.UpdateTypeDetails(ctx, service.Type{TypeID: 34, Name: "Tritanium", MarketGroupID: &g, Volume: &pv, PackagedVolume: &pv})
	_ = db.SetKV(ctx, "static_loaded_at", time.Now().UTC().Format(time.RFC3339))

	cfg := &config.Config{AdminToken: token, AdminUser: "admin", AdminPassword: "correct horse", RateLimit: 50, RateBurst: 200}
	esi := ingestion.NewESIClient("http://127.0.0.1:1", "test", 100, 2)
	ing := ingestion.NewIngestor(esi, db)
	return NewServer(cfg, db, service.NewAnalysis(db), ing, nil).Handler(), db
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestEndpoints(t *testing.T) {
	h := newTestServer(t, "")
	paths := []string{
		"/api/v1/health",
		"/api/v1/regions",
		"/api/v1/months",
		"/api/v1/groups",
		"/api/v1/groups/1857?region=10000043",
		"/api/v1/groups/0",
		"/api/v1/groups/1857/trend?region=10000043",
		"/api/v1/market?region=10000002&category=1857",
		"/api/v1/types/search?q=trit",
		"/api/v1/types?ids=34",
		"/api/v1/types/34/compare",
		"/api/v1/types/34/history?regions=10000002",
		"/api/v1/types/34/monthly",
		"/api/v1/types/34/snapshots",
		"/api/v1/prices?types=34",
		"/api/v1/movers?region=10000002",
		"/api/v1/heatmap?group=1857",
		"/api/v1/arbitrage?from=10000002&to=10000043&min_margin=1",
		"/api/v1/index",
		"/api/v1/tracked",
		"/api/v1/crossmarket/gap?typeId=34&regionId=10000043",
		"/api/v1/crossmarket/gaps?regionId=10000002",
		"/api/v1/system/vulnerability",
		"/api/v1/predictions?regionId=10000002",
	}
	for _, p := range paths {
		rec := get(t, h, p)
		if rec.Code != 200 {
			t.Errorf("%s -> %d: %s", p, rec.Code, rec.Body.String())
			continue
		}
		if !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s returned invalid JSON", p)
		}
	}

	// Arbitrage should find Tritanium: buy 4.0 in Jita, sell 4.6 into Domain buy orders.
	var arb struct {
		Rows []service.ArbitrageRow `json:"rows"`
	}
	_ = json.Unmarshal(get(t, h, "/api/v1/arbitrage?from=10000002&to=10000043&min_margin=1&tax=0").Body.Bytes(), &arb)
	if len(arb.Rows) != 1 || arb.Rows[0].TypeID != 34 {
		t.Fatalf("arbitrage rows: %+v", arb.Rows)
	}

	if rec := get(t, h, "/api/v1/types/34/compare?format=csv"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Domain") {
		t.Errorf("csv export failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"/api/v1/types/abc", "/api/v1/groups/1857?month=bad", "/api/v1/arbitrage?from=1&to=1", "/api/v1/nope"} {
		if rec := get(t, h, p); rec.Code < 400 {
			t.Errorf("%s should fail, got %d", p, rec.Code)
		}
	}
	if rec := get(t, h, "/api/v1/types/999999"); rec.Code != 404 {
		t.Errorf("unknown type should 404, got %d", rec.Code)
	}
}

func TestNonFiniteParamsIgnored(t *testing.T) {
	h := newTestServer(t, "")
	for _, q := range []string{"tax=NaN", "min_margin=NaN", "max_margin=Inf", "tax=-Inf"} {
		rec := get(t, h, "/api/v1/arbitrage?from=10000002&to=10000043&"+q)
		if rec.Code != 200 || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s -> %d %s", q, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "NaN") {
			t.Errorf("%s leaked NaN into the response", q)
		}
	}
}

func TestAppraisalEndpoint(t *testing.T) {
	h := newTestServer(t, "")
	rec := httptest.NewRecorder()
	body := `{"text":"Tritanium 100\nNope Item","location":10000002}`
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/appraisal", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("appraisal -> %d: %s", rec.Code, rec.Body.String())
	}
	var res service.Appraisal
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Qty != 100 || res.Totals.Sell != 400 || len(res.Unknown) != 1 {
		t.Fatalf("unexpected appraisal: %+v", res)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/appraisal", strings.NewReader("not json")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body should 400, got %d", rec.Code)
	}
}

func TestIndexCacheInvalidatedByWatchlist(t *testing.T) {
	h := newTestServer(t, "tok")
	basket := func() int {
		var idx struct {
			BasketSize int `json:"basket_size"`
		}
		_ = json.Unmarshal(get(t, h, "/api/v1/index").Body.Bytes(), &idx)
		return idx.BasketSize
	}
	if n := basket(); n != 1 {
		t.Fatalf("basket %d", n)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/tracked/34", nil)
	req.Header.Set("X-Admin-Token", "tok")
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("untrack -> %d", rec.Code)
	}
	if n := basket(); n != 0 {
		t.Fatalf("index served stale basket of %d after untrack", n)
	}
}

func TestAdminToken(t *testing.T) {
	h := newTestServer(t, "s3cret")
	body := `{"type_id":34}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tracked", strings.NewReader(body)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tracked", strings.NewReader(body))
	req.Header.Set("X-Admin-Token", "s3cret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("expected 200 with token, got %d: %s", rec.Code, rec.Body.String())
	}
}
