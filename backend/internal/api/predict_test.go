package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"eden-index/internal/config"
	"eden-index/internal/service"
)

func TestPredictionAPI(t *testing.T) {
	handler, db := newTestServerDB(t, "")
	ctx := context.Background()
	now := time.Now().UTC()
	const days = 30
	rows := make([]service.HistoryRow, 0, days)
	for i := 0; i < days; i++ {
		avg := 10 + 0.02*float64(i)
		rows = append(rows, service.HistoryRow{
			Day: now.AddDate(0, 0, -days+1+i).Format("2006-01-02"), Average: avg, Highest: avg, Lowest: avg, Volume: 100,
		})
	}
	if err := db.ReplaceHistory(ctx, 10000002, 34, rows); err != nil {
		t.Fatal(err)
	}
	day := now.Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, 10000002, day, []service.Snapshot{{
		TypeID: 34, SellMin: f(11), SellP5: f(10), BuyMax: f(8), BuyP5: f(9), SellVolume: 100,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, 10000002, day, 1, 1); err != nil {
		t.Fatal(err)
	}

	// newTestServerDB builds the handler tree; predictionRoutes is registered
	// here so the test does not depend on server.go wiring.
	srv := NewServer(&config.Config{}, db, service.NewAnalysis(db), nil, nil)
	mux := http.NewServeMux()
	srv.predictionRoutes(mux)
	handler = mux

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/prediction/34/10000002", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail -> %d: %s", rec.Code, rec.Body.String())
	}
	var p service.PricePrediction
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("invalid detail json: %v", err)
	}
	if p.TypeID != 34 || p.RegionID != 10000002 || p.HistoryDays != days {
		t.Errorf("detail = %+v", p)
	}
	if math.Abs(p.CurrentSellP5-10) > 1e-9 {
		t.Errorf("current sell p5 = %v, want 10", p.CurrentSellP5)
	}
	if p.PredictedAvg <= 0 || p.PredictedSellP5 <= 0 || p.PredictedBuyMax <= 0 {
		t.Errorf("invalid prediction values: %+v", p)
	}

	// GET is a read-only preview: it must not persist a prediction snapshot.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/predictions?regionId=10000002", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list -> %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Count       int                       `json:"count"`
		Predictions []service.PricePrediction `json:"predictions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("invalid list json: %v", err)
	}
	if list.Count != 0 || len(list.Predictions) != 0 {
		t.Errorf("GET detail persisted a prediction: count = %d, predictions = %d", list.Count, len(list.Predictions))
	}

	// The explicit POST action computes and stores the snapshot.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/prediction/34/10000002", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST detail -> %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/predictions?regionId=10000002", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list -> %d: %s", rec.Code, rec.Body.String())
	}
	list = struct {
		Count       int                       `json:"count"`
		Predictions []service.PricePrediction `json:"predictions"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("invalid list json: %v", err)
	}
	if list.Count != 1 || len(list.Predictions) != 1 {
		t.Errorf("list count = %d, predictions = %d, want 1/1", list.Count, len(list.Predictions))
	}

	for _, path := range []string{
		"/api/v1/prediction/999999/10000002",
		"/api/v1/prediction/0/10000002",
		"/api/v1/prediction/34/0",
		"/api/v1/prediction/abc/10000002",
	} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s -> %d, want 404: %s", path, rec.Code, rec.Body.String())
		}
	}
}
