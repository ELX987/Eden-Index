package ingestion

import (
	"context"
	"path/filepath"
	"testing"

	"eden-index/internal/service"
)

func TestEnsurePlexMarket(t *testing.T) {
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "plex.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ing := NewIngestor(nil, db)
	if err := ing.EnsurePlexMarket(ctx); err != nil {
		t.Fatal(err)
	}
	regions, err := db.ListRegions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range regions {
		if r.RegionID == service.PlexRegion {
			found = true
			if r.Name != "Global PLEX Market" || r.SpaceClass != "Global" {
				t.Fatalf("PLEX region: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("global PLEX region was not created")
	}
	if typ, err := db.GetType(ctx, service.PlexTypeID); err != nil || typ == nil || typ.Name != "PLEX" {
		t.Fatalf("PLEX type: %+v, %v", typ, err)
	}
	tracked, err := db.TrackedTypes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, tt := range tracked {
		if tt.TypeID == service.PlexTypeID {
			found = true
		}
	}
	if !found {
		t.Fatal("PLEX was not tracked")
	}
	if !marketRegion(service.PlexRegion) {
		t.Fatal("global PLEX region is not considered a market region")
	}
	if got := ClassifyRegion(service.PlexRegion, "GPMR-01"); got != "Global" {
		t.Fatalf("class = %q", got)
	}
	plexRegions, err := ing.MarketRegionsForType(ctx, service.PlexTypeID)
	if err != nil || len(plexRegions) != 1 || plexRegions[0] != service.PlexRegion {
		t.Fatalf("PLEX type regions: %v, %v", plexRegions, err)
	}
	normalRegions, err := ing.MarketRegionsForType(ctx, 34)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range normalRegions {
		if id == service.PlexRegion {
			t.Fatal("normal items must not be routed to the global PLEX region")
		}
	}
}
