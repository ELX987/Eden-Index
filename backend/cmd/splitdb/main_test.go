package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eden-index/internal/service"
)

func TestDeriveSplitPath(t *testing.T) {
	cases := []struct {
		name   string
		source string
		outDir string
		suffix string
		want   string
	}{
		{
			name:   "plain file name",
			source: "eden-index.db",
			suffix: "-contracts",
			want:   "eden-index-contracts.db",
		},
		{
			name:   "directory path",
			source: filepath.Join("data", "eden-index.db"),
			suffix: "-industry",
			want:   filepath.Join("data", "eden-index-industry.db"),
		},
		{
			name:   "dots in file name",
			source: filepath.Join("data", "eve.prod.db"),
			suffix: "-combat",
			want:   filepath.Join("data", "eve.prod-combat.db"),
		},
		{
			name:   "explicit out dir",
			source: filepath.Join("data", "eve.db"),
			outDir: filepath.Join("out", "split"),
			suffix: "-contracts",
			want:   filepath.Join("out", "split", "eve-contracts.db"),
		},
		{
			name:   "no extension",
			source: filepath.Join("data", "evedb"),
			suffix: "-industry",
			want:   filepath.Join("data", "evedb-industry"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveSplitPath(tc.source, tc.outDir, tc.suffix); got != tc.want {
				t.Fatalf("deriveSplitPath(%q, %q, %q) = %q, want %q", tc.source, tc.outDir, tc.suffix, got, tc.want)
			}
		})
	}
}

func TestSplitSQLiteEndToEnd(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "eden-index.db")
	seedMonolithicDB(t, source)

	refExpected := tableCountsAt(t, source, service.ReferenceTableNames)
	marketExpected := tableCountsAt(t, source, service.TablesForDomain(service.DomainMarket))
	domainExpected := map[string]map[string]int64{}
	for _, domain := range []string{service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
		domainExpected[domain] = tableCountsAt(t, source, service.TablesForDomain(domain))
	}

	res, err := SplitSQLite(ctx, source, "", SplitOptions{Vacuum: true})
	if err != nil {
		t.Fatalf("SplitSQLite: %v", err)
	}
	if res == nil {
		t.Fatal("SplitSQLite returned nil result")
	}
	if res.Mode != "split" || !res.SourceModified || !res.Verified || !res.Vacuumed {
		t.Fatalf("unexpected result flags: %+v", res)
	}
	if res.SourceSizeAfterBytes <= 0 || res.SourceSizeBeforeBytes <= 0 {
		t.Fatalf("unexpected source sizes before=%d after=%d", res.SourceSizeBeforeBytes, res.SourceSizeAfterBytes)
	}
	contractsPath := filepath.Join(dir, "eden-index-contracts.db")
	industryPath := filepath.Join(dir, "eden-index-industry.db")
	combatPath := filepath.Join(dir, "eden-index-combat.db")
	targets := map[string]string{
		service.DomainContracts: contractsPath,
		service.DomainIndustry:  industryPath,
		service.DomainCombat:    combatPath,
	}
	for domain, path := range targets {
		if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
			t.Fatalf("target %s file %q missing or empty: %v", domain, path, err)
		}
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
			t.Fatalf("target %s WAL was not checkpointed (size %d)", domain, fi.Size())
		}
	}

	// Source keeps exactly market + reference tables and no moved tables.
	remaining := listTablesAt(t, source)
	movedSet := map[string]bool{}
	for _, domain := range []string{service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
		for _, table := range service.TablesForDomain(domain) {
			movedSet[table] = true
			if remaining[table] {
				t.Errorf("source still contains moved table %s", table)
			}
		}
	}
	for _, table := range service.ReferenceTableNames {
		if !remaining[table] {
			t.Errorf("source lost reference table %s", table)
		}
	}
	for _, table := range service.TablesForDomain(service.DomainMarket) {
		if !remaining[table] {
			t.Errorf("source lost market table %s", table)
		}
	}

	gotRef := tableCountsAt(t, source, service.ReferenceTableNames)
	assertCountsEqual(t, "source reference", gotRef, refExpected)
	gotMarket := tableCountsAt(t, source, service.TablesForDomain(service.DomainMarket))
	assertCountsEqual(t, "source market", gotMarket, marketExpected)
	assertMarketSamples(t, source)

	// Each target has its own schema, reference rows and seeded domain rows.
	for domain, path := range targets {
		gotTables := listTablesAt(t, path)
		for _, table := range service.ReferenceTableNames {
			if !gotTables[table] {
				t.Errorf("%s target missing reference table %s", domain, table)
			}
		}
		for _, table := range service.TablesForDomain(domain) {
			if !gotTables[table] {
				t.Errorf("%s target missing table %s", domain, table)
			}
		}
		for _, other := range []string{service.DomainMarket, service.DomainContracts, service.DomainIndustry, service.DomainCombat} {
			if other == domain {
				continue
			}
			for _, table := range service.TablesForDomain(other) {
				if gotTables[table] {
					t.Errorf("%s target unexpectedly contains %s table %s", domain, other, table)
				}
			}
		}
		assertCountsEqual(t, domain+" target reference", tableCountsAt(t, path, service.ReferenceTableNames), refExpected)
		assertCountsEqual(t, domain+" target domain", tableCountsAt(t, path, service.TablesForDomain(domain)), domainExpected[domain])
	}

	// The split files also open cleanly through service.OpenStores after the
	// copy connections have closed (verifies WAL flush and server compatibility).
	stores, err := service.OpenStores("sqlite", service.StoreDSNs{
		Market:    source,
		Contracts: contractsPath,
		Industry:  industryPath,
		Combat:    combatPath,
	})
	if err != nil {
		t.Fatalf("OpenStores on split files: %v", err)
	}
	counts, err := stores.Counts(ctx)
	if err != nil {
		_ = stores.Close()
		t.Fatalf("Stores.Counts: %v", err)
	}
	if err := stores.Close(); err != nil {
		t.Fatalf("close stores: %v", err)
	}
	wantCounts := map[string]int64{
		"contracts":              domainExpected[service.DomainContracts]["contracts"],
		"contract_items":         domainExpected[service.DomainContracts]["contract_items"],
		"industry_opportunities": domainExpected[service.DomainIndustry]["industry_opportunities"],
		"battles":                domainExpected[service.DomainCombat]["battles"],
		"battle_killmails":       domainExpected[service.DomainCombat]["battle_killmails"],
	}
	for table, want := range wantCounts {
		if counts[table] != want {
			t.Errorf("Stores.Counts()[%s] = %d, want %d", table, counts[table], want)
		}
	}

	// Re-running without -force must fail and leave everything intact.
	if _, err := SplitSQLite(ctx, source, "", SplitOptions{}); err == nil {
		t.Fatal("re-run without force succeeded; expected existing-target error")
	} else if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("re-run without force error = %v, want already exists", err)
	}
	if listTablesAt(t, source)["contracts"] {
		t.Fatal("failed re-run modified source")
	}
	assertCountsEqual(t, "target contracts after failed re-run", tableCountsAt(t, contractsPath, service.TablesForDomain(service.DomainContracts)), domainExpected[service.DomainContracts])

	// Re-running with -force succeeds and recreates target files. Because the
	// source has already been split, domain tables are recreated empty while
	// reference rows are copied again.
	resForce, err := SplitSQLite(ctx, source, "", SplitOptions{Force: true, Vacuum: false})
	if err != nil {
		t.Fatalf("re-run with force: %v", err)
	}
	if resForce == nil || resForce.Vacuumed {
		t.Fatalf("unexpected force result: %+v", resForce)
	}
	for _, path := range []string{contractsPath, industryPath, combatPath} {
		if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
			t.Fatalf("force did not recreate %q: %v", path, err)
		}
	}
	assertCountsEqual(t, "recreated contracts reference", tableCountsAt(t, contractsPath, service.ReferenceTableNames), refExpected)
	if !listTablesAt(t, contractsPath)["contracts"] {
		t.Fatal("recreated contracts target missing contracts table")
	}
}

func TestSplitForceOverwritesExistingTargetsFromMonolithicSource(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "eden-index.db")
	seedMonolithicDB(t, source)
	refExpected := tableCountsAt(t, source, service.ReferenceTableNames)
	contractExpected := tableCountsAt(t, source, service.TablesForDomain(service.DomainContracts))
	industryExpected := tableCountsAt(t, source, service.TablesForDomain(service.DomainIndustry))
	combatExpected := tableCountsAt(t, source, service.TablesForDomain(service.DomainCombat))

	// Pre-existing junk split files must block a normal run and be overwritten
	// with -force.
	for _, name := range []string{"eden-index-contracts.db", "eden-index-industry.db", "eden-index-combat.db"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("junk not sqlite"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SplitSQLite(ctx, source, "", SplitOptions{}); err == nil {
		t.Fatal("split succeeded without -force over existing targets")
	}
	if listTablesAt(t, source)["contracts"] == false {
		t.Fatal("source was modified despite refusing to overwrite targets")
	}
	if got, err := os.ReadFile(filepath.Join(dir, "eden-index-contracts.db")); err != nil || string(got) != "junk not sqlite" {
		t.Fatalf("existing target was modified without force: %q, %v", got, err)
	}

	res, err := SplitSQLite(ctx, source, "", SplitOptions{Force: true, Vacuum: false})
	if err != nil {
		t.Fatalf("force split: %v", err)
	}
	if res.Vacuumed {
		t.Fatal("Vacuumed true when vacuum disabled")
	}
	contractsPath := filepath.Join(dir, "eden-index-contracts.db")
	industryPath := filepath.Join(dir, "eden-index-industry.db")
	combatPath := filepath.Join(dir, "eden-index-combat.db")
	assertCountsEqual(t, "contracts target", tableCountsAt(t, contractsPath, service.TablesForDomain(service.DomainContracts)), contractExpected)
	assertCountsEqual(t, "industry target", tableCountsAt(t, industryPath, service.TablesForDomain(service.DomainIndustry)), industryExpected)
	assertCountsEqual(t, "combat target", tableCountsAt(t, combatPath, service.TablesForDomain(service.DomainCombat)), combatExpected)
	for _, path := range []string{contractsPath, industryPath, combatPath} {
		assertCountsEqual(t, "reference "+filepath.Base(path), tableCountsAt(t, path, service.ReferenceTableNames), refExpected)
	}
}

func TestSplitSQLiteOutDirAndVerifyOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	outDir := filepath.Join(dir, "split-out")
	source := filepath.Join(dir, "eve.prod.db")
	seedMonolithicDB(t, source)
	refExpected := tableCountsAt(t, source, service.ReferenceTableNames)
	contractExpected := tableCountsAt(t, source, service.TablesForDomain(service.DomainContracts))

	res, err := SplitSQLite(ctx, source, outDir, SplitOptions{Vacuum: false})
	if err != nil {
		t.Fatalf("split with out-dir: %v", err)
	}
	if res.OutDir != outDir {
		t.Fatalf("OutDir = %q, want %q", res.OutDir, outDir)
	}
	contractsPath := filepath.Join(outDir, "eve.prod-contracts.db")
	industryPath := filepath.Join(outDir, "eve.prod-industry.db")
	combatPath := filepath.Join(outDir, "eve.prod-combat.db")
	for _, path := range []string{contractsPath, industryPath, combatPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing out-dir target %q: %v", path, err)
		}
	}

	verify, err := SplitSQLite(ctx, source, outDir, SplitOptions{VerifyOnly: true})
	if err != nil {
		t.Fatalf("verify-only: %v", err)
	}
	if verify.Mode != "verify" || verify.SourceModified || !verify.Verified || verify.Vacuumed {
		t.Fatalf("unexpected verify-only result: %+v", verify)
	}
	if len(verify.ReferenceTables) != len(service.ReferenceTableNames) {
		t.Fatalf("verify result reference tables = %d", len(verify.ReferenceTables))
	}
	assertCountsEqual(t, "verified refs", tableCountsAt(t, contractsPath, service.ReferenceTableNames), refExpected)

	// A tampered reference table must make verify-only fail with a count mismatch.
	tamperRawDB(t, contractsPath, `DELETE FROM regions WHERE region_id=10000002`)
	if _, err := SplitSQLite(ctx, source, outDir, SplitOptions{VerifyOnly: true}); err == nil {
		t.Fatal("verify-only did not detect tampered target")
	} else if !strings.Contains(err.Error(), "row count mismatch") {
		t.Fatalf("tampered verify error = %v", err)
	}
	if got := tableCountsAt(t, contractsPath, service.ReferenceTableNames)["regions"]; got != 0 {
		t.Fatalf("tampered row was not deleted: %v", got)
	}
	// Restore the row so the remaining assertions reflect a healthy split.
	tamperRawDB(t, contractsPath, `INSERT INTO regions (region_id, name, space_class, description) VALUES (10000002, 'The Forge', 'empire', 'trade hub')`)
	if _, err := SplitSQLite(ctx, source, outDir, SplitOptions{VerifyOnly: true}); err != nil {
		t.Fatalf("verify-only after restore: %v", err)
	}
	assertCountsEqual(t, "contracts after restore", tableCountsAt(t, contractsPath, service.TablesForDomain(service.DomainContracts)), contractExpected)

	// Missing targets make verify-only fail clearly.
	if err := os.Remove(contractsPath); err != nil {
		t.Fatal(err)
	}
	if _, err := SplitSQLite(ctx, source, outDir, SplitOptions{VerifyOnly: true}); err == nil {
		t.Fatal("verify-only succeeded with missing target")
	} else if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing target verify error = %v", err)
	}
}

func TestSplitSQLiteErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	if _, err := SplitSQLite(ctx, filepath.Join(dir, "missing.db"), "", SplitOptions{}); err == nil {
		t.Fatal("missing source did not error")
	} else if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing source error = %v", err)
	}

	textPath := filepath.Join(dir, "notes.db")
	if err := os.WriteFile(textPath, []byte("this is definitely not sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SplitSQLite(ctx, textPath, "", SplitOptions{}); err == nil {
		t.Fatal("text source did not error")
	} else if !strings.Contains(err.Error(), "not a SQLite database") || !strings.Contains(err.Error(), "SQLite") {
		t.Fatalf("text source error = %v", err)
	}

	emptyPath := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SplitSQLite(ctx, emptyPath, "", SplitOptions{}); err == nil {
		t.Fatal("empty file source did not error")
	} else if !strings.Contains(err.Error(), "not a SQLite database") {
		t.Fatalf("empty file error = %v", err)
	}

	if _, err := SplitSQLite(ctx, dir, "", SplitOptions{}); err == nil {
		t.Fatal("directory source did not error")
	} else if !strings.Contains(err.Error(), "directory") {
		t.Fatalf("directory source error = %v", err)
	}
}

func seedMonolithicDB(t *testing.T, path string) {
	t.Helper()
	db, err := service.NewDatabase("sqlite", path)
	if err != nil {
		t.Fatalf("create monolithic database: %v", err)
	}
	defer db.Close()
	ctx := context.Background()

	stmts := []string{
		// Reference tables.
		`INSERT INTO regions (region_id, name, space_class, description) VALUES (10000002, 'The Forge', 'empire', 'trade hub')`,
		`INSERT INTO types (type_id, name, market_group_id) VALUES (34, 'Tritanium', 1)`,
		`INSERT INTO solar_systems (system_id, name, region_id, security, security_band) VALUES (30000142, 'Jita', 10000002, 0.9, 'high')`,
		`INSERT INTO eve_names (id, name, category, system_id) VALUES (30000142, 'Jita', 'solar_system', 30000142)`,
		`INSERT INTO sde_types (type_id, name, group_id, category_id) VALUES (1001, 'Rifter', 25, 6)`,
		`INSERT INTO kv (k, v) VALUES ('fixture', 'value')`,

		// Market domain.
		`INSERT INTO market_groups (market_group_id, parent_id, name, has_types) VALUES (1, NULL, 'Materials', 1)`,
		`INSERT INTO market_snapshots (region_id, type_id, day, sell_min, buy_max, sell_volume, buy_volume, sell_orders, buy_orders, updated_at)
			VALUES (10000002, 34, '2026-12-23', 5.5, 5.1, 1000, 1200, 10, 8, '2026-12-23T12:00:00Z')`,
		`INSERT INTO market_history (region_id, type_id, day, average, highest, lowest, volume, order_count)
			VALUES (10000002, 34, '2026-12-23', 5.25, 5.8, 5.0, 5000, 42)`,
		`INSERT INTO history_status (region_id, type_id, fetched_at, row_count) VALUES (10000002, 34, '2026-12-23T12:00:00Z', 1)`,
		`INSERT INTO tracked_types (type_id, source, added_at) VALUES (34, 'seed', '2026-12-23T12:00:00Z')`,
		`INSERT INTO job_runs (job, started_at, finished_at, status, items) VALUES ('snapshots', '2026-12-23T12:00:00Z', '2026-12-23T12:01:00Z', 'ok', 1)`,
		`INSERT INTO snapshot_monthly (region_id, type_id, month, days) VALUES (10000002, 34, '2026-12', 1)`,

		// Contracts domain.
		`INSERT INTO contracts (contract_id, region_id, type, title, date_issued, date_expired, first_seen, last_seen)
			VALUES (1001, 10000002, 'item_exchange', 'Tritanium lot', '2026-12-20T00:00:00Z', '2026-12-27T00:00:00Z', '2026-12-20T00:00:00Z', '2026-12-23T00:00:00Z')`,
		`INSERT INTO contract_items (contract_id, record_id, type_id, quantity) VALUES (1001, 1, 34, 100)`,
		`INSERT INTO contract_values (contract_id, valued_at, value_sell, value_buy) VALUES (1001, '2026-12-23T00:00:00Z', 550, 500)`,
		`INSERT INTO contract_index_daily (day, region_id, contracts, indexed) VALUES ('2026-12-23', 10000002, 1, 1)`,

		// Industry domain.
		`INSERT INTO sde_imports (build, source, checksum, imported_at, blueprint_count, recipe_count, type_count)
			VALUES ('test-build', 'fixture', 'abc123', '2026-12-23T00:00:00Z', 1, 1, 2)`,
		`INSERT INTO industry_recipe (recipe_id, blueprint_type_id, activity, output_type_id, output_quantity, sde_version)
			VALUES (1, 999, 'manufacturing', 1001, 1, 'test-build')`,
		`INSERT INTO industry_recipe_input (recipe_id, material_type_id, base_quantity) VALUES (1, 34, 10)`,
		`INSERT INTO industry_recipe_skill (recipe_id, skill_type_id, level) VALUES (1, 5001, 1)`,
		`INSERT INTO industry_system_index (system_id, activity, cost_index, fetched_at) VALUES (30000142, 'manufacturing', 0.05, '2026-12-23T00:00:00Z')`,
		`INSERT INTO industry_opportunities (region_id, profile_id, type_id, blueprint_type_id, activity, computed_at)
			VALUES (10000002, 'npc-max', 1001, 999, 'manufacturing', '2026-12-23T00:00:00Z')`,

		// Combat domain.
		`INSERT INTO battles (id, source, source_id, title, started_at, ended_at, region_id, system_id, imported_at, updated_at)
			VALUES (1, 'test', 'battle-1', 'Jita skirmish', '2026-12-23T00:00:00Z', '2026-12-23T01:00:00Z', 10000002, 30000142, '2026-12-23T01:00:00Z', '2026-12-23T01:00:00Z')`,
		`INSERT INTO battle_killmails (killmail_id, battle_id, killmail_hash, occurred_at, system_id, region_id, victim_ship_name, created_at)
			VALUES (7001, 1, 'hash-7001', '2026-12-23T00:05:00Z', 30000142, 10000002, 'Rifter', '2026-12-23T01:00:00Z')`,
		`INSERT INTO killmail_items (killmail_id, item_index, item_type_id, item_name, quantity_destroyed)
			VALUES (7001, 0, 1001, 'Rifter', 1)`,
		`INSERT INTO insurance_prices (type_id, level, cost, payout, fetched_at) VALUES (1001, 'basic', 10, 20, '2026-12-23T00:00:00Z')`,
		`INSERT INTO battle_participants (battle_id, entity_type, entity_id, role) VALUES (1, 'character', 9001, 'attacker')`,
		`INSERT INTO combat_region_daily (region_id, day, kills, battles, updated_at) VALUES (10000002, '2026-12-23', 1, 1, '2026-12-23T01:00:00Z')`,
	}
	for _, stmt := range stmts {
		if _, err := db.DB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed statement failed: %v\n%s", err, stmt)
		}
	}
}

func rawOpenShort(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatalf("open %q: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Fatalf("ping %q: %v", path, err)
	}
	return db
}

func listTablesAt(t *testing.T, path string) map[string]bool {
	t.Helper()
	db := rawOpenShort(t, path)
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables in %q: %v", path, err)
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

func tableCountsAt(t *testing.T, path string, tables []string) map[string]int64 {
	t.Helper()
	db := rawOpenShort(t, path)
	defer db.Close()
	out := make(map[string]int64, len(tables))
	for _, table := range tables {
		var n int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + strings.ReplaceAll(table, `"`, `""`) + `"`).Scan(&n); err != nil {
			t.Fatalf("count %s in %q: %v", table, path, err)
		}
		out[table] = n
	}
	return out
}

func assertCountsEqual(t *testing.T, what string, got, want map[string]int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s count map size = %d, want %d (got=%v want=%v)", what, len(got), len(want), got, want)
	}
	for table, wantN := range want {
		gotN, ok := got[table]
		if !ok {
			t.Errorf("%s missing count for table %s", what, table)
			continue
		}
		if gotN != wantN {
			t.Errorf("%s count %s = %d, want %d", what, table, gotN, wantN)
		}
	}
}

func assertMarketSamples(t *testing.T, source string) {
	t.Helper()
	db := rawOpenShort(t, source)
	defer db.Close()
	var regionName, regionDesc, kvValue, jobStatus string
	var avg float64
	if err := db.QueryRow(`SELECT name, COALESCE(description,'') FROM regions WHERE region_id=10000002`).Scan(&regionName, &regionDesc); err != nil {
		t.Fatal(err)
	}
	if regionName != "The Forge" || regionDesc != "trade hub" {
		t.Fatalf("region sample changed: name=%q desc=%q", regionName, regionDesc)
	}
	if err := db.QueryRow(`SELECT v FROM kv WHERE k='fixture'`).Scan(&kvValue); err != nil {
		t.Fatal(err)
	}
	if kvValue != "value" {
		t.Fatalf("kv sample changed: %q", kvValue)
	}
	if err := db.QueryRow(`SELECT average FROM market_history WHERE region_id=10000002 AND type_id=34 AND day='2026-12-23'`).Scan(&avg); err != nil {
		t.Fatal(err)
	}
	if avg != 5.25 {
		t.Fatalf("market_history average changed: %v", avg)
	}
	if err := db.QueryRow(`SELECT status FROM job_runs WHERE job='snapshots'`).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if jobStatus != "ok" {
		t.Fatalf("job_runs status changed: %q", jobStatus)
	}
}

func tamperRawDB(t *testing.T, path, stmt string) {
	t.Helper()
	db := rawOpenShort(t, path)
	defer db.Close()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatalf("tamper %q with %q: %v", path, stmt, err)
	}
}
