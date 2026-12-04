package ingestion

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eden-index/internal/service"
)

type nopReporter struct{ errs []string }

func (r *nopReporter) Progress(string)           {}
func (r *nopReporter) AddItems(int)              {}
func (r *nopReporter) Error(c string, err error) { r.errs = append(r.errs, c+": "+err.Error()) }

func merZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create("data/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMERImport(t *testing.T) {
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "mer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	day := month.Format("2006-01") + "-02"
	body := merZip(t, map[string]string{
		"money_supply.csv":                   "history_date,character_isk,corporation_isk,total_isk,isk_velocity,isk_velocity_wo_accessories\n" + day + ",2,1,3,0.2,0.1\n",
		"key_economic_figures_by_region.csv": "region_name,destroyed_value,mined_value,produced_value,trade_value,loyalty_points,npc_bounties\nThe Forge,1,2,3,100,0,0\n\"Wormhole (Shattered, Drifter and Thera)\",1,1,1,5,0,0\n",
		"static_solarsystems.csv":            "solarsystem_id,solarsystem_name,solarsystem_metagroup,region_id,region_name\n30000142,Jita,High Sec,10000002,The Forge\n",
		"kill_dump.csv":                      "kill_datetime,kill_solarsystem_id,victim_ship_type_id,ccp_isk_lost,ccp_isk_destroyed\n" + day + " 00:00:01,30000142,587,1000,800\n" + day + " 01:00:00,30000142,587,500,500\n",
	})
	want := "/EVEOnline_MER_" + month.Format("200601") + ".zip"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != want {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	rep := &nopReporter{}
	m := NewMERImporter(db, "", srv.URL, "test", 2)
	if err := m.Run(ctx, rep); err != nil {
		t.Fatal(err)
	}
	// Datasets absent from the test zip are reported, not fatal.
	if len(rep.errs) == 0 || !strings.Contains(strings.Join(rep.errs, "\n"), "missing from report") {
		t.Fatalf("expected missing-file warnings, got %v", rep.errs)
	}
	_, supply, _ := db.LatestMERValue(ctx, "money_supply", "total_isk")
	if supply != 3 {
		t.Fatalf("money supply %v", supply)
	}
	figs, _ := db.MERSeries(ctx, "region_figures", "", "", "", "", []string{"trade_value"}, []string{"Wormhole (Shattered, Drifter and Thera)"})
	if len(figs) != 1 || figs[0].Value != 5 || figs[0].Day != month.Format("2006-01")+"-01" {
		t.Fatalf("region figures %+v", figs)
	}
	kills, _ := db.MERSeries(ctx, "kills_region", "", "", "", "", []string{"kills", "isk_lost"}, []string{"The Forge"})
	if len(kills) != 2 {
		t.Fatalf("kills %+v", kills)
	}
	for _, k := range kills {
		if (k.Metric == "kills" && k.Value != 2) || (k.Metric == "isk_lost" && k.Value != 1500) {
			t.Fatalf("kill aggregate %+v", k)
		}
	}
	// A second run finds the month already loaded and the older one missing.
	if err := m.Run(ctx, rep); err != nil {
		t.Fatal(err)
	}
}

func TestMEREverefIndex(t *testing.T) {
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "mer-index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	key := month.Format("200601")
	year := month.Format("2006")
	day := month.Format("2006-01") + "-02"
	body := merZip(t, map[string]string{
		"money_supply.csv":                   "history_date,character_isk,corporation_isk,total_isk,isk_velocity,isk_velocity_wo_accessories\n" + day + ",2,1,3,0.2,0.1\n",
		"key_economic_figures_by_region.csv": "region_name,destroyed_value,mined_value,produced_value,trade_value,loyalty_points,npc_bounties\nThe Forge,1,2,3,100,0,0\n",
	})
	var srv *httptest.Server
	indexHits, zipHits := 0, 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ccp/mer/" + year + "/index.json":
			indexHits++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"files":[{"name":"EVEOnline_MER_%s.zip","url":"%s/ccp/mer/%s/EVEOnline_MER_%s.zip","size":%d}]}`,
				key, srv.URL, year, key, len(body))
		case "/ccp/mer/" + year + "/EVEOnline_MER_" + key + ".zip":
			zipHits++
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := NewMERImporter(db, "", srv.URL+"/ccp/mer", "test", 1)
	if err := m.Run(ctx, &nopReporter{}); err != nil {
		t.Fatal(err)
	}
	if indexHits == 0 {
		t.Fatal("year index was not requested")
	}
	if zipHits != 1 {
		t.Fatalf("zip requests = %d", zipHits)
	}
	if _, v, _ := db.LatestMERValue(ctx, "money_supply", "total_isk"); v != 3 {
		t.Fatalf("money supply from EVE Ref index: %v", v)
	}
}

func TestMERDefaultURLLayouts(t *testing.T) {
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	everef := NewMERImporter(nil, "", "https://data.everef.net/ccp/mer", "", 1)
	if got, want := everef.defaultURL(month), "https://data.everef.net/ccp/mer/2026/EVEOnline_MER_202611.zip"; got != want {
		t.Fatalf("EVE Ref URL = %q, want %q", got, want)
	}
	legacy := NewMERImporter(nil, "", "https://cdn.example/mer", "", 1)
	if got, want := legacy.defaultURL(month), "https://cdn.example/mer/EVEOnline_MER_202611.zip"; got != want {
		t.Fatalf("legacy URL = %q, want %q", got, want)
	}
}

func TestMERLocalFolder(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := service.NewDatabase("sqlite", filepath.Join(tmp, "mer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := filepath.Join(tmp, "MER", "202609", "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var kills strings.Builder
	kills.WriteString("kill_datetime,kill_solarsystem_id,victim_ship_type_id,ccp_isk_lost,ccp_isk_destroyed\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&kills, "2026-09-14 21:%02d:00,30000142,587,1000,600\n", i)
	}
	kills.WriteString("2026-09-15 03:00:00,30000142,587,5,5\n")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("money_supply.csv", "history_date,character_isk,corporation_isk,total_isk,isk_velocity,isk_velocity_wo_accessories\n2026-09-30,2,1,3,0.2,0.1\n")
	write("static_solarsystems.csv", "solarsystem_id,solarsystem_name,solarsystem_metagroup,region_id,region_name\n30000142,Jita,High Sec,10000002,The Forge\n")
	write("kill_dump.csv", kills.String())

	m := NewMERImporter(db, filepath.Join(tmp, "MER"), "", "test", 12)
	if err := m.Run(ctx, &nopReporter{}); err != nil {
		t.Fatal(err)
	}
	if _, v, _ := db.LatestMERValue(ctx, "money_supply", "total_isk"); v != 3 {
		t.Fatalf("money supply from local folder: %v", v)
	}
	battles, _ := db.MERSeries(ctx, "battles", "", "", "", "", []string{"kills", "isk_lost"}, nil)
	if len(battles) != 2 || battles[0].Day != "2026-09-14" || !strings.HasPrefix(battles[0].Key, "21:00 | Jita") {
		t.Fatalf("battles %+v", battles)
	}
	if latest, _ := db.GetKV(ctx, "mer_latest"); latest != "202609" {
		t.Fatalf("mer_latest %q", latest)
	}
	// Unchanged files are not re-imported; an edited report is.
	write("money_supply.csv", "history_date,character_isk,corporation_isk,total_isk,isk_velocity,isk_velocity_wo_accessories\n2026-09-30,2,1,4,0.2,0.1\n")
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "money_supply.csv"), future, future)
	if err := m.Run(ctx, &nopReporter{}); err != nil {
		t.Fatal(err)
	}
	if _, v, _ := db.LatestMERValue(ctx, "money_supply", "total_isk"); v != 4 {
		t.Fatalf("edited report not re-imported: %v", v)
	}
}
