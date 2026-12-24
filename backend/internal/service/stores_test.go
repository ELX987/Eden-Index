package service

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func openStoreFixture(t *testing.T) (*Stores, StoreDSNs) {
	t.Helper()
	dir := t.TempDir()
	dsns := StoreDSNs{
		Market:    filepath.Join(dir, "eden-index.db"),
		Contracts: filepath.Join(dir, "eden-index-contracts.db"),
		Industry:  filepath.Join(dir, "eden-index-industry.db"),
		Combat:    filepath.Join(dir, "eden-index-combat.db"),
	}
	s, err := OpenStores("sqlite", dsns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dsns
}

func listDBTables(t *testing.T, ctx context.Context, db *Database) map[string]bool {
	t.Helper()
	rows, err := db.query(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func storeHandles(s *Stores) map[string]*Database {
	return map[string]*Database{
		DomainMarket:    s.Market,
		DomainContracts: s.Contracts,
		DomainIndustry:  s.Industry,
		DomainCombat:    s.Combat,
	}
}

func TestSchemaSplitDomainsAndTableSets(t *testing.T) {
	ctx := context.Background()
	s, _ := openStoreFixture(t)
	domains := storeHandles(s)
	if len(s.All()) != 4 {
		t.Fatalf("distinct handles = %d, want 4", len(s.All()))
	}
	owner := map[string]string{}
	for _, ref := range ReferenceTableNames {
		owner[ref] = "reference"
	}
	for _, domain := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
		for _, table := range TablesForDomain(domain) {
			if prev, ok := owner[table]; ok {
				t.Errorf("table %s assigned to both %s and %s", table, prev, domain)
			}
			owner[table] = domain
		}
	}
	for domain, db := range domains {
		if db.Domain() != domain {
			t.Fatalf("domain = %q, want %q", db.Domain(), domain)
		}
		if len(db.refPeers) != 3 {
			t.Fatalf("%s refPeers = %d, want 3", domain, len(db.refPeers))
		}
		tables := listDBTables(t, ctx, db)
		for _, ref := range ReferenceTableNames {
			if !tables[ref] {
				t.Errorf("%s database missing reference table %s", domain, ref)
			}
		}
		for _, own := range TablesForDomain(domain) {
			if !tables[own] {
				t.Errorf("%s database missing owned table %s", domain, own)
			}
		}
		for _, otherDomain := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
			if otherDomain == domain {
				continue
			}
			for _, table := range TablesForDomain(otherDomain) {
				if tables[table] {
					t.Errorf("%s database unexpectedly contains %s table %s", domain, otherDomain, table)
				}
			}
		}
	}

	full, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "full.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	fullTables := listDBTables(t, ctx, full)
	wantTables := map[string]bool{}
	for _, ref := range ReferenceTableNames {
		wantTables[ref] = true
	}
	for _, domain := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
		for _, table := range TablesForDomain(domain) {
			if wantTables[table] {
				t.Fatalf("table %s assigned twice in ownership lists", table)
			}
			wantTables[table] = true
		}
	}
	if len(fullTables) != len(wantTables) {
		t.Errorf("full schema has %d tables, ownership lists %d", len(fullTables), len(wantTables))
	}
	for table := range fullTables {
		if !wantTables[table] {
			t.Errorf("full schema table %s not assigned to a domain", table)
		}
	}
	for table := range wantTables {
		if !fullTables[table] {
			t.Errorf("owned table %s missing from full schema", table)
		}
	}
	if got, want := SchemaSQLFor(DomainAll, "sqlite"), SchemaSQL("sqlite"); got != want {
		t.Fatal("SchemaSQLFor(all, sqlite) differs from SchemaSQL(sqlite)")
	}
	if got, want := SchemaSQLFor(DomainAll, "postgres"), SchemaSQL("postgres"); got != want {
		t.Fatal("SchemaSQLFor(all, postgres) differs from SchemaSQL(postgres)")
	}
	for _, domain := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
		for _, driver := range []string{"sqlite", "postgres"} {
			ddl := SchemaSQLFor(domain, driver)
			if strings.Contains(ddl, "{{AUTOID}}") {
				t.Errorf("%s/%s schema left {{AUTOID}} unreplaced", domain, driver)
			}
			if ddl == "" {
				t.Errorf("%s/%s schema is empty", domain, driver)
			}
			for _, ref := range ReferenceTableNames {
				if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS "+ref+" (") {
					t.Errorf("%s/%s schema missing reference table %s", domain, driver, ref)
				}
			}
		}
	}
	if !strings.Contains(SchemaSQLFor(DomainIndustry, "postgres"), "BIGSERIAL PRIMARY KEY") {
		t.Fatal("postgres industry schema missing BIGSERIAL AUTOID")
	}
	if !strings.Contains(SchemaSQLFor(DomainIndustry, "sqlite"), "INTEGER PRIMARY KEY AUTOINCREMENT") {
		t.Fatal("sqlite industry schema missing AUTOINCREMENT AUTOID")
	}
}

func TestStoresReferenceWriteThrough(t *testing.T) {
	ctx := context.Background()
	s, _ := openStoreFixture(t)
	handles := []struct {
		name string
		db   *Database
	}{
		{"market", s.Market},
		{"contracts", s.Contracts},
		{"industry", s.Industry},
		{"combat", s.Combat},
	}
	eachDB := func(what string, check func(t *testing.T, db *Database)) {
		t.Helper()
		for _, h := range handles {
			t.Run(what+"/"+h.name, func(t *testing.T) { check(t, h.db) })
		}
	}

	if err := s.Market.UpsertRegion(ctx, Region{RegionID: 10000002, Name: "The Forge", SpaceClass: "empire", Description: "trade hub"}); err != nil {
		t.Fatal(err)
	}
	eachDB("UpsertRegion", func(t *testing.T, db *Database) {
		regs, err := db.ListRegions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got *Region
		for i := range regs {
			if regs[i].RegionID == 10000002 {
				got = &regs[i]
			}
		}
		if got == nil || got.Name != "The Forge" || got.SpaceClass != "empire" {
			t.Fatalf("region = %+v", got)
		}
		var description string
		if err := db.queryRow(ctx, `SELECT COALESCE(description,'') FROM regions WHERE region_id=?`, 10000002).Scan(&description); err != nil {
			t.Fatal(err)
		}
		if description != "trade hub" {
			t.Fatalf("region description = %q", description)
		}
	})

	if err := s.Contracts.SetRegionClass(ctx, 10000002, "Empire"); err != nil {
		t.Fatal(err)
	}
	if err := s.Industry.SetRegionSnapshotMeta(ctx, 10000002, "2026-12-24", 12, 7); err != nil {
		t.Fatal(err)
	}
	eachDB("SetRegionWriters", func(t *testing.T, db *Database) {
		regs, err := db.ListRegions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(regs) != 1 {
			t.Fatalf("regions = %+v", regs)
		}
		r := regs[0]
		if r.SpaceClass != "Empire" || r.LastSnapshotDay != "2026-12-24" || r.ActiveOrders != 12 || r.ActiveTypes != 7 || r.LastSnapshotAt == "" {
			t.Fatalf("region metadata = %+v", r)
		}
	})

	groupID := 1857
	if err := s.Market.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &groupID}}); err != nil {
		t.Fatal(err)
	}
	eachDB("UpsertTypeNames", func(t *testing.T, db *Database) {
		typ, err := db.GetType(ctx, 34)
		if err != nil || typ == nil {
			t.Fatalf("type 34 = %+v, %v", typ, err)
		}
		if typ.Name != "Tritanium" || typ.MarketGroupID == nil || *typ.MarketGroupID != 1857 {
			t.Fatalf("type = %+v", typ)
		}
	})

	vol, pvol := 0.01, 0.02
	if err := s.Contracts.UpdateTypeDetails(ctx, Type{TypeID: 34, Name: "Tritanium", Volume: &vol, PackagedVolume: &pvol, Description: "metal"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Industry.UpdateTypePrices(ctx, map[int][2]float64{34: {4.5, 5.5}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Combat.InsertTypeNamesIfMissing(ctx, []Type{{TypeID: 999, Name: "Orphan Item"}, {TypeID: 34, Name: "Must Not Overwrite"}}); err != nil {
		t.Fatal(err)
	}
	eachDB("TypeWriters", func(t *testing.T, db *Database) {
		typ, err := db.GetType(ctx, 34)
		if err != nil || typ == nil {
			t.Fatalf("type 34 = %+v, %v", typ, err)
		}
		if typ.Volume == nil || *typ.Volume != 0.01 || typ.PackagedVolume == nil || *typ.PackagedVolume != 0.02 ||
			typ.Description != "metal" || typ.DetailsAt == "" || typ.AveragePrice == nil || *typ.AveragePrice != 4.5 ||
			typ.AdjustedPrice == nil || *typ.AdjustedPrice != 5.5 || typ.Name != "Tritanium" {
			t.Fatalf("updated type = %+v", typ)
		}
		orphan, err := db.GetType(ctx, 999)
		if err != nil || orphan == nil || orphan.Name != "Orphan Item" {
			t.Fatalf("orphan type = %+v, %v", orphan, err)
		}
	})

	if err := s.Combat.UpsertNames(ctx, []EveName{{ID: 30000142, Name: "Jita", Category: "solar_system", SystemID: 30000142}}); err != nil {
		t.Fatal(err)
	}
	eachDB("UpsertNames", func(t *testing.T, db *Database) {
		names, err := db.Names(ctx, []int64{30000142})
		if err != nil {
			t.Fatal(err)
		}
		n, ok := names[30000142]
		if !ok || n.Name != "Jita" || n.Category != "solar_system" || n.SystemID != 30000142 {
			t.Fatalf("names = %+v", names)
		}
	})

	const solarCSV = "solarsystem_id,solarsystem_name,solarsystem_metagroup,region_id,region_name,solarsystem_x,solarsystem_y,solarsystem_z\n" +
		"30000142,Jita,High Sec,10000002,The Forge,1,2,3\n"
	loadSolar := func(db *Database) error {
		return db.LoadSolarSystemsFromOpen(ctx, func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(solarCSV)), nil
		})
	}
	if err := loadSolar(s.Market); err != nil {
		t.Fatal(err)
	}
	eachDB("LoadSolarSystemsFromOpen", func(t *testing.T, db *Database) {
		sys := readSolarForTest(t, ctx, db, 30000142)
		if sys.Name != "Jita" || sys.RegionID != 10000002 || sys.SecurityBand != "high" || sys.Security != 0.7 || sys.X != 1 || sys.Y != 2 || sys.Z != 3 {
			t.Fatalf("solar system = %+v", sys)
		}
	})

	if err := s.Contracts.UpsertSolarSystems(ctx, []SolarSystem{{
		SystemID: 30000142, Name: "Jita", RegionID: 10000002, Security: 0.9459,
		SecurityBand: "high", Constellation: "Kimotoro", X: 1, Y: 2, Z: 3,
	}}); err != nil {
		t.Fatal(err)
	}
	eachDB("UpsertSolarSystems", func(t *testing.T, db *Database) {
		sys := readSolarForTest(t, ctx, db, 30000142)
		if sys.Security != 0.9459 || sys.Constellation != "Kimotoro" {
			t.Fatalf("exact solar system = %+v", sys)
		}
	})
	if err := loadSolar(s.Industry); err != nil {
		t.Fatal(err)
	}
	eachDB("MERReloadPreservesExact", func(t *testing.T, db *Database) {
		sys := readSolarForTest(t, ctx, db, 30000142)
		if sys.Security != 0.9459 || sys.Constellation != "Kimotoro" {
			t.Fatalf("MER reload overwrote exact solar system = %+v", sys)
		}
	})

	sdeTypes := []SDEType{
		{TypeID: 1001, Name: "Rifter", GroupID: 25, GroupName: "Frigate", CategoryID: 6, CategoryName: "Ship", Volume: 27289, PackagedVolume: 27289, PortionSize: 1, Published: true, BasePrice: 1000},
		{TypeID: 1002, Name: "Hidden Blueprint", GroupID: 0, Published: false},
	}
	if err := s.Industry.ReplaceSDE(ctx, SDEImport{Build: "test-build", Source: "fixture", TypeCount: len(sdeTypes)}, sdeTypes, nil); err != nil {
		t.Fatal(err)
	}
	eachDB("ReplaceSDE", func(t *testing.T, db *Database) {
		var n int64
		if err := db.queryRow(ctx, `SELECT COUNT(*) FROM sde_types`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != int64(len(sdeTypes)) {
			t.Fatalf("sde_types count = %d, want %d", n, len(sdeTypes))
		}
		var name, groupName string
		if err := db.queryRow(ctx, `SELECT name, group_name FROM sde_types WHERE type_id=1001`).Scan(&name, &groupName); err != nil {
			t.Fatal(err)
		}
		if name != "Rifter" || groupName != "Frigate" {
			t.Fatalf("sde type = %q %q", name, groupName)
		}
		typeName, err := db.GetType(ctx, 1001)
		if err != nil || typeName == nil || typeName.Name != "Rifter" {
			t.Fatalf("published SDE type mirror = %+v, %v", typeName, err)
		}
		hidden, err := db.GetType(ctx, 1002)
		if err != nil || hidden != nil {
			t.Fatalf("unpublished SDE type should not be mirrored: %+v, %v", hidden, err)
		}
	})
	imp, err := s.Industry.SDEImportStatus(ctx)
	if err != nil || imp == nil || imp.Build != "test-build" {
		t.Fatalf("local SDE import = %+v, %v", imp, err)
	}

	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping stores: %v", err)
	}
}

func TestStoresReferenceSyncErrorIsWrapped(t *testing.T) {
	ctx := context.Background()
	s, _ := openStoreFixture(t)
	if err := s.Contracts.Close(); err != nil {
		t.Fatal(err)
	}
	err := s.Market.UpsertTypeNames(ctx, []Type{{TypeID: 55, Name: "Broken Sync"}})
	if err == nil {
		t.Fatal("expected sync error from closed peer")
	}
	if !strings.Contains(err.Error(), "sync types to contracts") {
		t.Fatalf("error %q not wrapped with target domain", err)
	}
}

func TestStoresCountsSizeAndSingleStore(t *testing.T) {
	ctx := context.Background()
	s, dsns := openStoreFixture(t)
	if err := s.Market.UpsertRegion(ctx, Region{RegionID: 10000002, Name: "The Forge", SpaceClass: "empire"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Contracts.exec(ctx, `INSERT INTO contracts
		(contract_id, region_id, type, date_issued, date_expired, first_seen, last_seen)
		VALUES (1, 10000002, 'item_exchange', '2026-01-01', '2026-02-01', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Contracts.exec(ctx, `INSERT INTO contract_items (contract_id, record_id, type_id, quantity)
		VALUES (1, 1, 34, 10)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Industry.exec(ctx, `INSERT INTO industry_opportunities
		(region_id, profile_id, type_id, blueprint_type_id, computed_at)
		VALUES (10000002, 'npc-max', 34, 999, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Combat.exec(ctx, `INSERT INTO battles
		(source, started_at, ended_at, imported_at, updated_at)
		VALUES ('test', '2026-01-01T00:00:00Z', '2026-01-01T01:00:00Z', '2026-01-01T01:00:00Z', '2026-01-01T01:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Combat.exec(ctx, `INSERT INTO battle_killmails
		(killmail_id, battle_id, occurred_at, created_at)
		VALUES (42, 1, '2026-01-01T00:05:00Z', '2026-01-01T01:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	counts, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{
		"regions": 1, "types": 1, "contracts": 1, "contract_items": 1,
		"industry_opportunities": 1, "battles": 1, "battle_killmails": 1,
	}
	for table, n := range want {
		if counts[table] != n {
			t.Errorf("count %s = %d, want %d (all counts: %v)", table, counts[table], n, counts)
		}
	}
	for _, table := range storeCountTables {
		if _, ok := counts[table]; !ok {
			t.Errorf("counts missing table %s", table)
		}
	}
	if counts["regions"] == 4 || counts["types"] == 4 {
		t.Fatalf("reference tables double counted: %v", counts)
	}

	partial := &Stores{Market: s.Market, Contracts: s.Contracts}
	partialCounts, err := partial.Counts(ctx)
	if err != nil {
		t.Fatalf("partial stores counts errored: %v", err)
	}
	if partialCounts["battles"] != 0 || partialCounts["industry_opportunities"] != 0 {
		t.Fatalf("partial counts = %v", partialCounts)
	}

	var wantSize int64
	for _, db := range s.All() {
		var dsn string
		switch db {
		case s.Market:
			dsn = dsns.Market
		case s.Contracts:
			dsn = dsns.Contracts
		case s.Industry:
			dsn = dsns.Industry
		case s.Combat:
			dsn = dsns.Combat
		}
		n, err := db.SizeBytes(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		wantSize += n
	}
	gotSize, err := s.SizeBytes(ctx, dsns)
	if err != nil {
		t.Fatal(err)
	}
	if gotSize != wantSize || gotSize <= 0 {
		t.Fatalf("SizeBytes = %d, want %d", gotSize, wantSize)
	}

	singlePath := filepath.Join(t.TempDir(), "single.db")
	singleDB, err := NewDatabase("sqlite", singlePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = singleDB.Close() })
	single := SingleStore(singleDB)
	if single.Market != singleDB || single.Contracts != singleDB || single.Industry != singleDB || single.Combat != singleDB {
		t.Fatal("SingleStore fields do not all point at the input handle")
	}
	if len(single.All()) != 1 {
		t.Fatalf("SingleStore All() = %d handles", len(single.All()))
	}
	if err := single.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	singleCounts, err := single.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range storeCountTables {
		if _, ok := singleCounts[table]; !ok {
			t.Fatalf("SingleStore counts missing %s", table)
		}
	}
	singleDSNs := StoreDSNs{Market: singlePath, Contracts: singlePath, Industry: singlePath, Combat: singlePath}
	if n, err := single.SizeBytes(ctx, singleDSNs); err != nil || n <= 0 {
		t.Fatalf("SingleStore SizeBytes = %d, %v", n, err)
	}
	if err := single.Close(); err != nil {
		t.Fatal(err)
	}
	if err := single.Ping(ctx); err == nil {
		t.Fatal("Ping after SingleStore.Close succeeded")
	}
}

func TestStoresClose(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dsns := StoreDSNs{
		Market:    filepath.Join(dir, "m.db"),
		Contracts: filepath.Join(dir, "c.db"),
		Industry:  filepath.Join(dir, "i.db"),
		Combat:    filepath.Join(dir, "x.db"),
	}
	s, err := OpenStores("sqlite", dsns)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Ping(ctx); err == nil {
		t.Fatal("Ping after Close succeeded")
	}
	if _, err := OpenStores("sqlite", StoreDSNs{Market: dsns.Market, Contracts: "", Industry: dsns.Industry, Combat: dsns.Combat}); err == nil {
		t.Fatal("OpenStores accepted an empty DSN")
	}
}
