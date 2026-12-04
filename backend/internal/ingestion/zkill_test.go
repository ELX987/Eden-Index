package ingestion

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseZkillStatsClassifiesActivity(t *testing.T) {
	body := `[
		{
			"shipsDestroyed": 120,
			"shipsLost": 30,
			"iskDestroyed": 25000000000,
			"iskLost": 4000000000,
			"activePilots": 42,
			"groups": [
				{"groupName": "Dreadnought", "shipsDestroyed": 4, "shipsLost": 1, "iskDestroyed": 12000000000},
				{"groupName": "Supercarrier", "shipsDestroyed": 1, "shipsLost": 0, "iskDestroyed": 20000000000},
				{"groupName": "Black Ops", "shipsDestroyed": 2, "shipsLost": 1, "iskDestroyed": 3000000000},
				{"groupName": "Mining Barge", "shipsDestroyed": 8, "shipsLost": 3, "iskDestroyed": 900000000},
				{"groupName": "Battleship", "shipsDestroyed": 20, "shipsLost": 10, "iskDestroyed": 5000000000}
			]
		}
	]`
	z, err := parseZkillStats(30000142, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if z.SystemID != 30000142 || z.Kills != 120 || z.ISKDestroyed != 25000000000 || z.ISKLost != 4000000000 {
		t.Fatalf("header: %+v", z)
	}
	if z.CapitalEngagements != 5 || z.SuperEngagements != 1 || z.BlackOpsEngagements != 3 {
		t.Fatalf("capital/super/blackops: %+v", z)
	}
	if z.MiningShips != 11 || z.RattingShips != 30 {
		t.Fatalf("mining/ratting: %+v", z)
	}
	if len(z.TopGroups) == 0 || z.TopGroups[0].Name != "Supercarrier" {
		t.Fatalf("top groups: %+v", z.TopGroups)
	}
}

func TestParseZkillStatsObjectGroupsAndMonths(t *testing.T) {
	now := time.Now().UTC()
	cur, prev := now.Format("200601"), now.AddDate(0, -1, 0).Format("200601")
	body := fmt.Sprintf(`{
		"shipsDestroyed": 100000,
		"iskDestroyed": 1000000000000,
		"activepvp": {"characters": {"count": 42}},
		"groups": {
			"485": {"shipsDestroyed": 5000, "iskDestroyed": 1000000000},
			"659": {"shipsDestroyed": 50, "iskDestroyed": 1000000000},
			"898": {"shipsDestroyed": 100, "iskDestroyed": 1000000000},
			"463": {"shipsDestroyed": 200, "iskDestroyed": 1000000000},
			"27":  {"shipsDestroyed": 1000, "iskDestroyed": 1000000000}
		},
		"months": {
			"%s": {"year": %d, "month": %d, "shipsDestroyed": 5000, "iskDestroyed": 100000000000},
			"%s": {"year": %d, "month": %d, "shipsDestroyed": 1000, "iskDestroyed": 20000000000}
		}
	}`, prev, now.AddDate(0, -1, 0).Year(), int(now.AddDate(0, -1, 0).Month()),
		cur, now.Year(), int(now.Month()))
	z, err := parseZkillStats(30000142, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if z.Kills <= 0 || z.ISKDestroyed <= 0 {
		t.Fatalf("rolling totals: %+v", z)
	}
	if z.ActivePilots != 42 {
		t.Errorf("active pilots = %v", z.ActivePilots)
	}
	if z.CapitalEngagements <= 0 || z.SuperEngagements <= 0 || z.BlackOpsEngagements <= 0 ||
		z.MiningShips <= 0 || z.RattingShips <= 0 {
		t.Fatalf("group activity: %+v", z)
	}
	if len(z.TopGroups) == 0 || z.TopGroups[0].Name == "" {
		t.Fatalf("top groups: %+v", z.TopGroups)
	}
}

func TestZkillRolling30(t *testing.T) {
	months := map[string]zkillMonth{
		"202611": {Year: 2026, Month: 11, ShipsDestroyed: 3000, ISKDestroyed: 300},
		"202612": {Year: 2026, Month: 12, ShipsDestroyed: 1000, ISKDestroyed: 100},
	}
	kills, isk := zkillRolling30(months, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), 1e6, 1e9)
	if math.Abs(kills-2900) > 1e-6 || math.Abs(isk-290) > 1e-6 {
		t.Fatalf("rolling 30: kills=%v isk=%v", kills, isk)
	}
}

func TestZkillClientFetchesAndHandlesNotFound(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.URL.Query().Get("missing") != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"shipsDestroyed":7,"shipsLost":2,"iskDestroyed":1000,"iskLost":200}`))
	}))
	defer srv.Close()

	c := NewZkillClient(srv.URL, "test-agent", 1000)
	z, err := c.SystemStats(context.Background(), 30000142, 30)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/stats/solarSystemID/30000142/" {
		t.Fatalf("path = %q", path)
	}
	if z.Kills != 7 || z.ISKDestroyed != 1000 || z.ISKLost != 200 {
		t.Fatalf("stats: %+v", z)
	}

	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer notFound.Close()
	z, err = NewZkillClient(notFound.URL, "test-agent", 1000).SystemStats(context.Background(), 30000142, 30)
	if err != nil {
		t.Fatal(err)
	}
	if z.Kills != 0 || z.ISKDestroyed != 0 || z.Source != "zkillboard" {
		t.Fatalf("404 stats: %+v", z)
	}
}
