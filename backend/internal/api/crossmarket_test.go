package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"eden-index/internal/config"
	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

func crossMarketTestHandler(t *testing.T, db *service.Database) http.Handler {
	t.Helper()
	// Register the cross-market routes on a dedicated mux so the test can
	// exercise the handlers in isolation from the rest of the API tree.
	cfg := &config.Config{
		AdminToken:    "",
		AdminUser:     "admin",
		AdminPassword: "correct horse",
		RateLimit:     50,
		RateBurst:     200,
	}
	esi := ingestion.NewESIClient("http://127.0.0.1:1", "test", 100, 2)
	ing := ingestion.NewIngestor(esi, db)
	srv := NewServer(cfg, db, service.NewAnalysis(db), ing, nil)
	mux := http.NewServeMux()
	srv.crossMarketRoutes(mux)
	return mux
}

func TestCrossMarketAPI(t *testing.T) {
	_, db := newTestServerDB(t, "")
	ctx := t.Context()
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, service.ReferenceHub, day, []service.Snapshot{{
		TypeID: 34, SellMin: f(3.9), SellP5: f(4.0), SellVolume: 1000, BuyVolume: 1000,
	}}); err != nil {
		t.Fatal(err)
	}

	h := crossMarketTestHandler(t, db)
	rec := get(t, h, fmt.Sprintf("/api/v1/crossmarket/gap?typeId=34&regionId=10000043&hubId=%d", service.ReferenceHub))
	if rec.Code != http.StatusOK {
		t.Fatalf("gap -> %d: %s", rec.Code, rec.Body.String())
	}
	var single struct {
		Type struct {
			TypeID int `json:"type_id"`
		} `json:"type"`
		Hub struct {
			StationID int `json:"station_id"`
		} `json:"hub"`
		Gap struct {
			GapPct float64 `json:"gap_pct"`
		} `json:"gap"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &single); err != nil {
		t.Fatal(err)
	}
	if single.Type.TypeID != 34 || single.Hub.StationID != service.ReferenceHub {
		t.Fatalf("unexpected response metadata: %+v", single)
	}
	if single.Gap.GapPct <= 0 || single.Gap.GapPct >= 20 {
		t.Fatalf("gap_pct = %v, want between 0 and 20", single.Gap.GapPct)
	}

	g, err := service.NewAnalysis(db).CrossMarketGap(ctx, 34, 10000043, service.ReferenceHub)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordCrossMarketGap(ctx, *g); err != nil {
		t.Fatal(err)
	}
	rec = get(t, h, "/api/v1/crossmarket/gaps?regionId=10000043&minGap=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("list -> %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Count int `json:"count"`
		Gaps  []struct {
			TypeID int `json:"type_id"`
		} `json:"gaps"`
		Types map[int]struct {
			TypeID int `json:"type_id"`
		} `json:"types"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Count < 1 || len(list.Gaps) < 1 {
		t.Fatalf("list count = %d, gaps = %+v", list.Count, list.Gaps)
	}
	if list.Gaps[0].TypeID != 34 || list.Types[34].TypeID != 34 {
		t.Fatalf("list metadata = %+v", list)
	}

	for _, path := range []string{
		"/api/v1/crossmarket/gap?typeId=0&regionId=10000043",
		"/api/v1/crossmarket/gap?typeId=999999&regionId=10000043&hubId=60003760",
		"/api/v1/crossmarket/gaps?regionId=0",
	} {
		rec := get(t, h, path)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("%s -> %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := get(t, h, "/api/v1/crossmarket/gap?typeId=999999&regionId=10000043&hubId=60003760"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing type -> %d, want 404", rec.Code)
	}
}
