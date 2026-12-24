package service

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSolarSystemsMetagroupFallbackAndExactUpsert(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "solar.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.exec(ctx, `INSERT INTO regions (region_id, name, space_class) VALUES (10000002,'The Forge','empire'),(10000001,'Derelik','empire'),(11000033,'K-R00033','wormhole')`); err != nil {
		t.Fatal(err)
	}
	const csvBody = "solarsystem_id,solarsystem_name,solarsystem_metagroup,region_id,region_name,solarsystem_x,solarsystem_y,solarsystem_z\n" +
		"30000142,Jita,High Sec,10000002,The Forge,1,2,3\n" +
		"30000012,Asabona,Low Sec,10000001,Derelik,4,5,6\n" +
		"31000001,Sentinel MZ,\"Wormhole (Shattered, Drifter and Thera)\",11000033,K-R00033,7,8,9\n"
	err = db.LoadSolarSystemsFromOpen(ctx, func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(csvBody)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id   int
		band string
		sec  float64
	}{
		{30000142, "high", 0.7},
		{30000012, "low", 0.25},
		{31000001, "wormhole", -1.0},
	}
	for _, c := range cases {
		sys := readSolarForTest(t, ctx, db, c.id)
		if sys.SecurityBand != c.band || sys.Security != c.sec {
			t.Fatalf("system %d = %+v, want band %s sec %v", c.id, sys, c.band, c.sec)
		}
	}
	// Exact SDE rows override the approximation.
	if err := db.UpsertSolarSystems(ctx, []SolarSystem{{
		SystemID: 30000142, Name: "Jita", RegionID: 10000002, Security: 0.9459,
		SecurityBand: "high", Constellation: "Kimotoro", X: 1, Y: 2, Z: 3,
	}}); err != nil {
		t.Fatal(err)
	}
	// A later MER reload with metagroup-only data must preserve the exact value.
	if err := db.LoadSolarSystemsFromOpen(ctx, func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(csvBody)), nil
	}); err != nil {
		t.Fatal(err)
	}
	sys := readSolarForTest(t, ctx, db, 30000142)
	if sys.Security != 0.9459 || sys.Constellation != "Kimotoro" {
		t.Fatalf("exact values overwritten: %+v", sys)
	}
	if sys := readSolarForTest(t, ctx, db, 31000001); sys.SecurityBand != "wormhole" {
		t.Fatalf("wormhole band = %q", sys.SecurityBand)
	}
}

func readSolarForTest(t *testing.T, ctx context.Context, db *Database, id int) SolarSystem {
	t.Helper()
	var s SolarSystem
	err := db.queryRow(ctx, `SELECT system_id, name, region_id, security, security_band, constellation, x, y, z FROM solar_systems WHERE system_id=?`, id).
		Scan(&s.SystemID, &s.Name, &s.RegionID, &s.Security, &s.SecurityBand, &s.Constellation, &s.X, &s.Y, &s.Z)
	if err != nil {
		t.Fatalf("read system %d: %v", id, err)
	}
	return s
}

func TestSecurityBandFor(t *testing.T) {
	cases := []struct {
		region int
		sec    float64
		want   string
	}{
		{10000002, 0.95, "high"},
		{10000002, 0.45, "low"},
		{10000002, -0.1, "null"},
		{10000070, 0.2, "pochven"},
		{11000001, -1, "wormhole"},
	}
	for _, c := range cases {
		if got := SecurityBandFor(c.region, c.sec); got != c.want {
			t.Fatalf("SecurityBandFor(%d,%v)=%q want %q", c.region, c.sec, got, c.want)
		}
	}
}
