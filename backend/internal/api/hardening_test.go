package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eden-index/internal/config"
	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

func TestCanceledContextWritesExplicitResponse(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{context.Canceled, http.StatusRequestTimeout},
		{context.DeadlineExceeded, http.StatusGatewayTimeout},
	} {
		rec := httptest.NewRecorder()
		serverErr(rec, tc.err)
		if rec.Code != tc.code {
			t.Fatalf("serverErr(%v) -> %d, want %d", tc.err, rec.Code, tc.code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Fatalf("serverErr body = %q, err = %v", rec.Body.String(), err)
		}
		rec = httptest.NewRecorder()
		writeServiceErr(rec, fmt.Errorf("wrapped: %w", tc.err))
		if rec.Code != tc.code || rec.Body.Len() == 0 {
			t.Fatalf("writeServiceErr(%v) -> %d body=%q", tc.err, rec.Code, rec.Body.String())
		}
	}

	// A canceled request routed through gzip must still carry an explicit
	// status, JSON body and correct gzip headers.
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverErr(w, r.Context().Err())
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/regions", nil).WithContext(ctx)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestTimeout {
		t.Fatalf("canceled request -> %d, want 408", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	var body map[string]string
	if err := json.Unmarshal(plain, &body); err != nil || body["error"] == "" {
		t.Fatalf("canceled gzip body = %q", string(plain))
	}
}

func TestProxyAwareOriginAllowlist(t *testing.T) {
	makeReq := func(origin, host string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://internal:8080/api/v1/admin/login", strings.NewReader(`{}`))
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return r
	}
	s := &Server{cfg: &config.Config{TrustProxy: true}}
	r := makeReq("https://eden.example.com", "internal:8080")
	r.Header.Set("X-Forwarded-Host", "eden.example.com")
	r.Header.Set("X-Forwarded-Proto", "https")
	if !s.sameOrigin(r) {
		t.Fatal("trusted proxy origin should be accepted")
	}
	// Comma-separated forwarded hosts are common with chained proxies.
	r.Header.Set("X-Forwarded-Host", "other.example, eden.example.com")
	if !s.sameOrigin(r) {
		t.Fatal("forwarded host list should accept the matching public host")
	}
	if s.sameOrigin(makeReq("https://evil.example.com", "internal:8080")) {
		t.Fatal("unrelated origin should be rejected")
	}

	// Forwarded headers must not be trusted unless TrustProxy is enabled.
	noProxy := &Server{cfg: &config.Config{}}
	r = makeReq("https://eden.example.com", "internal:8080")
	r.Header.Set("X-Forwarded-Host", "eden.example.com")
	if noProxy.sameOrigin(r) {
		t.Fatal("spoofed X-Forwarded-Host must be rejected without TrustProxy")
	}

	// Explicit configured origins remain trustable without a proxy.
	cfg := &Server{cfg: &config.Config{CORSOrigin: "https://app.example.com, https://ops.example.com"}}
	if !cfg.sameOrigin(makeReq("https://ops.example.com", "internal")) {
		t.Fatal("configured CORS origin should be accepted")
	}
	wild := &Server{cfg: &config.Config{CORSOrigin: "*"}}
	if wild.sameOrigin(makeReq("https://evil.example.com", "internal")) {
		t.Fatal("wildcard CORS must not authorize state-changing origins")
	}

	// Sec-Fetch-Site cross-site is rejected even with a host match.
	r = makeReq("https://eden.example.com", "eden.example.com")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if s.sameOrigin(r) {
		t.Fatal("cross-site fetch metadata should be rejected")
	}

	// CORS reflects only configured origins from a comma-separated list.
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/regions", nil)
	req.Header.Set("Origin", "https://ops.example.com")
	cfg.cors(next).ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://ops.example.com" {
		t.Fatalf("ACAO = %q, want echoed configured origin", got)
	}
}

func TestMissingAssetReturns404(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>EDEN_SPA_MARKER</html>"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('eden')"), 0644); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: &config.Config{FrontendDir: dir}}
	fe := s.frontend()
	if fe == nil {
		t.Fatal("frontend handler missing")
	}
	rec := httptest.NewRecorder()
	fe.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing-file.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset -> %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "EDEN_SPA_MARKER") {
		t.Fatal("missing asset returned SPA HTML")
	}

	rec = httptest.NewRecorder()
	fe.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/assets -> %d, want 404", rec.Code)
	}

	rec = httptest.NewRecorder()
	fe.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/some/client/route", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "EDEN_SPA_MARKER") {
		t.Fatalf("SPA route -> %d body=%q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	fe.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("asset -> %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") == "" {
		t.Fatal("asset missing immutable cache header")
	}
}

func TestGzipCompressibleOnlyAndInterfaces(t *testing.T) {
	// JSON responses are gzip-compressed when requested.
	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})).ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("json gzip -> %d ce=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(zr)
	_ = zr.Close()
	if string(plain) != `{"ok":true}` {
		t.Fatalf("json payload = %q", plain)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
	}

	// Binary responses pass through untouched.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/bin", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{0, 1, 2, 3})
	})).ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rec.Body.Bytes(), []byte{0, 1, 2, 3}) {
		t.Fatalf("binary was modified: ce=%q body=%v", rec.Header().Get("Content-Encoding"), rec.Body.Bytes())
	}

	// No-body statuses must not gain a gzip stream.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/none", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Content-Encoding") != "" || rec.Body.Len() != 0 {
		t.Fatalf("204 -> %d ce=%q len=%d", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}

	// Preserve Flusher/Unwrap interfaces and handle a failing underlying writer.
	gz, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	base := httptest.NewRecorder()
	gw := &gzipResponseWriter{ResponseWriter: base, gz: gz}
	var _ http.Flusher = gw
	var _ interface{ Unwrap() http.ResponseWriter } = gw
	if gw.Unwrap() != base {
		t.Fatal("Unwrap did not return underlying writer")
	}
	gw.Header().Set("Content-Type", "application/json")
	gw.WriteHeader(http.StatusOK)
	_, _ = gw.Write([]byte(`{}`))
	gw.Flush()
	if err := gw.gz.Close(); err != nil {
		t.Fatal(err)
	}
	if !base.Flushed {
		t.Fatal("Flush did not propagate")
	}

	fw := &failingWriter{header: http.Header{}}
	req = httptest.NewRequest(http.MethodGet, "/api/fail", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	}))
	h.ServeHTTP(fw, req) // must not panic on write/close errors
	if fw.code == 0 {
		t.Fatal("failing writer never saw WriteHeader")
	}
}

type failingWriter struct {
	header http.Header
	code   int
}

func (f *failingWriter) Header() http.Header  { return f.header }
func (f *failingWriter) WriteHeader(code int) { f.code = code }
func (f *failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestExportErrorHandlingAndMetadata(t *testing.T) {
	// JSON encoding failures return a clean 500 instead of a truncated 200.
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"bad": make(chan int)})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("encode failure -> %d, want 500", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Fatalf("encode failure body = %q", rec.Body.String())
	}

	// CSV exports include metadata headers and parseable rows.
	rec = httptest.NewRecorder()
	rows := [][]string{{"34", "Tritanium"}, {"35", "Pyerite"}}
	if err := writeCSVWithMeta(rec, "test-export", []string{"type_id", "name"}, rows, &exportMeta{Total: 10}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("csv code = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Export-Rows"); got != "2" {
		t.Fatalf("X-Export-Rows = %q", got)
	}
	if got := rec.Header().Get("X-Export-Total"); got != "10" {
		t.Fatalf("X-Export-Total = %q", got)
	}
	if got := rec.Header().Get("X-Export-Truncated"); got != "true" {
		t.Fatalf("X-Export-Truncated = %q", got)
	}
	records, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(records) != 3 || records[2][1] != "Pyerite" {
		t.Fatalf("csv body = %q err=%v", rec.Body.String(), err)
	}

	// CSV response write errors are returned to the caller (and logged).
	if err := writeCSV(&failingWriter{header: http.Header{}}, "fail", []string{"a"}, [][]string{{"1"}}); err == nil {
		t.Fatal("writeCSV should surface response write errors")
	}
}

func TestCrossMarketDefinitionAndSymmetricDirection(t *testing.T) {
	h, db := newTestServerDB(t, "")
	ctx := context.Background()
	day := time.Now().UTC().Format("2006-01-02")
	// Make Domain cheaper than the Jita hub to exercise the reverse gap.
	if err := db.ReplaceSnapshot(ctx, 10000043, day, []service.Snapshot{{
		TypeID: 34, SellMin: f(2.9), SellP5: f(3.0), BuyMax: f(2.8), BuyP5: f(2.7), SellVolume: 1000, BuyVolume: 1000,
	}}); err != nil {
		t.Fatal(err)
	}

	rec := get(t, h, "/api/v1/crossmarket/gap?typeId=34&regionId=10000043&hubId=60003760")
	if rec.Code != http.StatusOK {
		t.Fatalf("gap -> %d: %s", rec.Code, rec.Body.String())
	}
	var resp CrossMarketGapResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Gap.GapPct >= 0 || resp.Gap.Direction != service.CrossMarketDirectionRegionToHub ||
		resp.Direction != service.CrossMarketDirectionRegionToHub {
		t.Fatalf("reverse gap = %+v direction=%q, want negative region_to_hub", resp.Gap, resp.Direction)
	}
	if resp.Gap.ProfitUnit <= 0 {
		t.Fatalf("reverse route profit_unit = %v, want > 0", resp.Gap.ProfitUnit)
	}
	if !strings.Contains(resp.Definition, "(region_price - hub_price) / hub_price * 100") {
		t.Fatalf("definition = %q", resp.Definition)
	}

	if err := db.RecordCrossMarketGap(ctx, service.CrossMarketGap{
		TypeID: 34, RegionID: 10000043, HubID: 60003760, SnapshotDay: day,
		RegionPrice: 3, HubPrice: 4, GapPct: -25, Direction: service.CrossMarketDirectionRegionToHub,
		Confidence: 80, ProfitUnit: 0.5,
	}); err != nil {
		t.Fatal(err)
	}
	rec = get(t, h, "/api/v1/crossmarket/gaps?regionId=10000043&minGap=2.5&direction=region_to_hub")
	if rec.Code != http.StatusOK {
		t.Fatalf("gaps -> %d: %s", rec.Code, rec.Body.String())
	}
	var gaps struct {
		MinGap     float64                  `json:"min_gap_pct"`
		Direction  string                   `json:"direction"`
		Definition string                   `json:"definition"`
		Count      int                      `json:"count"`
		Gaps       []service.CrossMarketGap `json:"gaps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gaps); err != nil {
		t.Fatal(err)
	}
	if gaps.MinGap != 2.5 || gaps.Direction != service.CrossMarketDirectionRegionToHub || gaps.Count != 1 ||
		len(gaps.Gaps) != 1 || gaps.Gaps[0].Direction != service.CrossMarketDirectionRegionToHub {
		t.Fatalf("gaps response = %+v", gaps)
	}
	if !strings.Contains(gaps.Definition, "gap_pct = (region_price - hub_price) / hub_price * 100") {
		t.Fatalf("gaps definition = %q", gaps.Definition)
	}
	// Symmetric filter: both directions uses absolute gap magnitude.
	rec = get(t, h, "/api/v1/crossmarket/gaps?regionId=10000043&minGap=2.5&direction=both")
	if rec.Code != http.StatusOK {
		t.Fatalf("both gaps -> %d: %s", rec.Code, rec.Body.String())
	}
	var both struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &both)
	if both.Count != 1 {
		t.Fatalf("both direction count = %d, want 1", both.Count)
	}
	if rec := get(t, h, "/api/v1/crossmarket/gaps?regionId=10000043&minGap=30&direction=both"); rec.Code != http.StatusOK {
		t.Fatalf("high minGap -> %d", rec.Code)
	} else {
		both = struct {
			Count int `json:"count"`
		}{}
		_ = json.Unmarshal(rec.Body.Bytes(), &both)
		if both.Count != 0 {
			t.Fatalf("arbitrary decimal minGap should filter symmetric gaps, got %d", both.Count)
		}
	}
	// Default direction keeps historical positive-only filtering.
	if rec := get(t, h, "/api/v1/crossmarket/gaps?regionId=10000043&minGap=2"); rec.Code != http.StatusOK {
		t.Fatalf("default gaps -> %d", rec.Code)
	} else {
		var def struct {
			Count int `json:"count"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &def)
		if def.Count != 0 {
			t.Fatalf("default direction returned reverse rows: %+v", def)
		}
	}
	for _, path := range []string{
		"/api/v1/crossmarket/gaps?regionId=10000043&minGap=abc",
		"/api/v1/crossmarket/gaps?regionId=10000043&minGap=NaN",
		"/api/v1/crossmarket/gaps?regionId=10000043&direction=sideways",
		"/api/v1/crossmarket/gaps?regionId=abc",
		"/api/v1/crossmarket/gap?typeId=abc&regionId=10000043",
	} {
		if rec := get(t, h, path); rec.Code != http.StatusBadRequest {
			t.Errorf("%s -> %d, want 400", path, rec.Code)
		}
	}
}

func TestRequestCostIndustryAndActions(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   float64
	}{
		{http.MethodPost, "/api/v1/industry/cost", 5},
		{http.MethodPost, "/api/v1/industry/tree", 5},
		{http.MethodPost, "/api/v1/industry/plan", 5},
		{http.MethodGet, "/api/v1/industry/overview", 3},
		{http.MethodGet, "/api/v1/industry/margin", 3},
		{http.MethodGet, "/api/v1/industry/profiles", 1},
		{http.MethodGet, "/api/v1/industry/recipes", 1},
		{http.MethodGet, "/api/v1/industry/items/34", 1},
		{http.MethodGet, "/api/v1/industry/history", 1},
		{http.MethodGet, "/api/v1/industry/forecast", 3},
		{http.MethodGet, "/api/v1/industry/blueprints/1/bpc-value", 3},
		{http.MethodPost, "/api/v1/prediction/34/10000002", 5},
		{http.MethodPost, "/api/v1/system/vulnerability/30000142/refresh", 5},
		{http.MethodPost, "/api/v1/arbitrage/jumps", 5},
		{http.MethodPost, "/api/v1/contracts/4242/queue", 3},
		{http.MethodPost, "/api/v1/types/35/details", 5},
		{http.MethodPost, "/api/v1/types/34/history", 3},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if got := requestCost(req); got != tc.want {
			t.Errorf("%s %s cost = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func newSideEffectServer(t *testing.T) (http.Handler, *service.Database, *ingestion.Worker, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	_, db := newTestServerDB(t, "")
	ctx := context.Background()
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	rows := make([]service.HistoryRow, 0, 30)
	for i := 0; i < 30; i++ {
		avg := 10 + 0.02*float64(i)
		rows = append(rows, service.HistoryRow{
			Day: now.AddDate(0, 0, -29+i).Format("2006-01-02"), Average: avg, Highest: avg, Lowest: avg, Volume: 100,
		})
	}
	if err := db.ReplaceHistory(ctx, 10000002, 34, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO solar_systems
		(system_id, name, region_id, security, security_band, constellation, x, y, z)
		VALUES (30000142, 'Jita', 10000002, 0.2, 'Low Sec', 'Heimatar', 100, 200, 300)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		dataset, key, metric string
		value                float64
	}{
		{"battles", "03:00 | Jita | The Forge | Low Sec", "kills", 120},
		{"battles", "03:00 | Jita | The Forge | Low Sec", "isk_lost", 1e10},
		{"region_figures", "The Forge", "trade_value", 1e12},
		{"region_figures", "The Forge", "produced_value", 1e12},
		{"region_figures", "The Forge", "destroyed_value", 1e11},
		{"region_figures", "The Forge", "npc_bounties", 1e9},
	} {
		day := today
		if row.dataset == "region_figures" {
			day = month
		}
		if _, err := db.DB.ExecContext(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value)
			VALUES (?, ?, ?, ?, ?)`, row.dataset, day, row.key, row.metric, row.value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO contracts
		(contract_id, region_id, type, start_location_id, end_location_id, price, reward,
		 date_issued, date_expired, active, first_seen, last_seen)
		VALUES (1, 10000002, 'item_exchange', 30000142, 30000142, 1e9, 5e8, ?, ?, 1, ?, ?)`,
		today, today, today, today); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO eve_names (id, name, category, system_id)
		VALUES (30000142, 'Jita', 'Solar System', 30000142)`); err != nil {
		t.Fatal(err)
	}
	seen := now.Format(time.RFC3339)
	c := service.Contract{ContractID: 4242, RegionID: 10000002, Type: "item_exchange", Title: "minerals", Price: 3000,
		DateIssued: seen, DateExpired: now.Add(48 * time.Hour).Format(time.RFC3339)}
	if _, err := db.UpsertContracts(ctx, 10000002, []service.Contract{c}, seen); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceContractItems(ctx, 4242, []service.ContractItem{{RecordID: 1, TypeID: 34, Quantity: 1000, Included: true}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTypeNames(ctx, []service.Type{{TypeID: 35, Name: "Pyerite"}}); err != nil {
		t.Fatal(err)
	}

	var zkHits, type35Hits atomic.Int64
	zk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/stats/") {
			zkHits.Add(1)
			_, _ = w.Write([]byte(`{"shipsDestroyed":7,"shipsLost":2,"iskDestroyed":1000,"iskLost":200}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(zk.Close)
	esi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/universe/types/35/") {
			type35Hits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"type_id":35,"name":"Pyerite","description":"desc","volume":0.01,"packaged_volume":0.01,"market_group_id":1857}`)
	}))
	t.Cleanup(esi.Close)

	ing := ingestion.NewIngestor(ingestion.NewESIClient(esi.URL, "test", 100, 2), db)
	worker := ingestion.NewWorker(ing, db, ingestion.Options{
		Zkill:          ingestion.NewZkillClient(zk.URL, "test", 1000),
		ZkillLimit:     10,
		HistoryWorkers: 1,
	})
	cfg := &config.Config{AdminToken: "test-token", RateLimit: 500, RateBurst: 500, APIConcurrency: 8}
	srv := NewServer(cfg, db, service.NewAnalysis(db), ing, worker)
	return srv.Handler(), db, worker, &zkHits, &type35Hits
}

func TestCrawlerGETsAreReadOnly(t *testing.T) {
	h, db, worker, zkHits, type35Hits := newSideEffectServer(t)
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/api/v1/groups/1857?region=10000002", http.StatusOK},
		{"/api/v1/market?region=10000002&category=1857", http.StatusOK},
		{"/api/v1/types/34/compare", http.StatusOK},
		{"/api/v1/types/34/history?regions=10000002", http.StatusOK},
		{"/api/v1/types/35", http.StatusOK},
		{"/api/v1/arbitrage?from=10000002&to=10000043&min_margin=1", http.StatusOK},
		{"/api/v1/prediction/34/10000002", http.StatusOK},
		{"/api/v1/system/vulnerability/30000142", http.StatusOK},
		{"/api/v1/contracts/4242?tax=0&broker=0", http.StatusOK},
	} {
		rec := get(t, h, tc.path)
		if rec.Code != tc.code {
			t.Errorf("GET %s -> %d, want %d: %s", tc.path, rec.Code, tc.code, rec.Body.String())
		}
		if rec.Header().Get("X-History-Queued") != "" {
			t.Errorf("GET %s set X-History-Queued", tc.path)
		}
	}
	if pending := worker.History.Stats().Pending; pending != 0 {
		t.Fatalf("GET sequence queued %d history jobs", pending)
	}
	if hits := zkHits.Load(); hits != 0 {
		t.Fatalf("GET sequence called zkill %d times", hits)
	}
	if hits := type35Hits.Load(); hits != 0 {
		t.Fatalf("GET /types/35 called ESI %d times", hits)
	}
	countRows := func(table string) int {
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	if n := countRows("type_predictions"); n != 0 {
		t.Fatalf("GET prediction persisted %d rows", n)
	}
	if n := countRows("system_zkill"); n != 0 {
		t.Fatalf("GET vulnerability persisted %d zkill rows", n)
	}
	if n := countRows("job_runs"); n != 0 {
		t.Fatalf("GET sequence started %d jobs", n)
	}

	// Explicit actions are allowed to write.
	if rec := post(h, "/api/v1/prediction/34/10000002", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("POST prediction -> %d: %s", rec.Code, rec.Body.String())
	}
	if n := countRows("type_predictions"); n != 1 {
		t.Fatalf("POST prediction persisted %d rows, want 1", n)
	}
	if rec := post(h, "/api/v1/system/vulnerability/30000142/refresh", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("POST vulnerability refresh -> %d: %s", rec.Code, rec.Body.String())
	}
	if hits := zkHits.Load(); hits != 1 {
		t.Fatalf("POST vulnerability refresh called zkill %d times, want 1", hits)
	}
	if n := countRows("system_zkill"); n != 1 {
		t.Fatalf("POST vulnerability refresh persisted %d rows, want 1", n)
	}
	if rec := post(h, "/api/v1/contracts/4242/queue?tax=0&broker=0", "", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST contract queue -> %d: %s", rec.Code, rec.Body.String())
	}
	if rec := post(h, "/api/v1/types/34/history?regions=10000002", "", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST type history queue -> %d: %s", rec.Code, rec.Body.String())
	}
	if rec := post(h, "/api/v1/groups/1857/history?region=10000002", "", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST group history queue -> %d: %s", rec.Code, rec.Body.String())
	}
	if rec := post(h, "/api/v1/types/35/details", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("POST type details -> %d: %s", rec.Code, rec.Body.String())
	}
	if hits := type35Hits.Load(); hits == 0 {
		t.Fatal("POST type details did not call ESI")
	}

	// Admin freshness metrics report the persisted zkill row.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/status", nil)
	req.Header.Set("X-Admin-Token", "test-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin status -> %d: %s", rec.Code, rec.Body.String())
	}
	var status struct {
		Zkill struct {
			Rows      int  `json:"rows"`
			FreshRows int  `json:"fresh_rows"`
			StaleRows int  `json:"stale_rows"`
			Fresh     bool `json:"fresh"`
		} `json:"zkill"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Zkill.Rows != 1 || status.Zkill.FreshRows != 1 || status.Zkill.StaleRows != 0 || !status.Zkill.Fresh {
		t.Fatalf("zkill freshness metrics = %+v", status.Zkill)
	}
}

func TestZkillLimiterIsContextAwareAndPersistenceFallback(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"shipsDestroyed":7,"shipsLost":2,"iskDestroyed":1000,"iskLost":200}`))
	}))
	defer srv.Close()

	client := ingestion.NewZkillClient(srv.URL, "test", 0.01) // 100s between requests
	if _, err := client.SystemStats(context.Background(), 1, 30); err != nil {
		t.Fatalf("prime request: %v", err)
	}

	ctxA, cancelA := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	doneA := make(chan error, 1)
	go func() {
		_, err := client.SystemStats(ctxA, 2, 30)
		doneA <- err
	}()
	time.Sleep(30 * time.Millisecond)
	ctxB, cancelB := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancelB()
	start := time.Now()
	_, errB := client.SystemStats(ctxB, 3, 30)
	elapsed := time.Since(start)
	cancelA()
	<-doneA
	if !errors.Is(errB, context.DeadlineExceeded) && !errors.Is(errB, context.Canceled) {
		t.Fatalf("second caller error = %v, want context cancellation", errB)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("second caller blocked for %v behind sleeping limiter", elapsed)
	}

	// Persistence via the daily job works on a fresh DB with only solar_systems
	// populated (no precomputed vulnerability scores) and records freshness.
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "zkill.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.DB.ExecContext(ctx, `INSERT INTO solar_systems
		(system_id, name, region_id, security, security_band, constellation, x, y, z)
		VALUES (30000142, 'Jita', 10000002, 0.9, 'High Sec', 'The Citadel', 100, 200, 300)`); err != nil {
		t.Fatal(err)
	}
	var jobHits atomic.Int64
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jobHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"shipsDestroyed":7,"shipsLost":2,"iskDestroyed":1000,"iskLost":200}`))
	}))
	defer fake.Close()
	ing := ingestion.NewIngestor(ingestion.NewESIClient("http://127.0.0.1:1", "test", 100, 2), db)
	worker := ingestion.NewWorker(ing, db, ingestion.Options{
		Zkill:          ingestion.NewZkillClient(fake.URL, "test", 1000),
		ZkillLimit:     10,
		HistoryWorkers: 1,
	})
	if err := worker.RunOnce(ctx, ingestion.JobZkill); err != nil {
		t.Fatalf("run zkill job: %v", err)
	}
	if hits := jobHits.Load(); hits == 0 {
		t.Fatal("zkill job did not fetch any system")
	}
	z, err := db.ZkillStats(ctx, 30000142)
	if err != nil {
		t.Fatal(err)
	}
	if z == nil || z.Kills != 7 {
		t.Fatalf("persisted zkill stats = %+v", z)
	}
	stale, err := db.ZkillStatsStale(ctx, 30000142, 24*time.Hour)
	if err != nil || stale {
		t.Fatalf("fresh stats reported stale=%v err=%v", stale, err)
	}
}
