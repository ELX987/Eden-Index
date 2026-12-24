// Package service contains the persistence layer and the market analysis
// algorithms used by the API.
package service

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/textutil"

	_ "github.com/jackc/pgx/v5/stdlib" // postgres driver ("pgx")
	_ "modernc.org/sqlite"             // pure-Go sqlite driver ("sqlite")
)

// Database wraps the SQL connection and hides dialect differences between
// SQLite (default, zero-config) and PostgreSQL.
type Database struct {
	DB       *sql.DB
	driver   string
	domain   string
	refPeers []*Database
}

// NewDatabase opens and migrates the monolithic database. driver is "sqlite"
// or "postgres".
func NewDatabase(driver, dsn string) (*Database, error) {
	return openDatabase(context.Background(), driver, dsn, DomainAll)
}

func openDatabase(ctx context.Context, driver, dsn, domain string) (*Database, error) {
	if !validDomain(domain) {
		return nil, fmt.Errorf("unsupported database domain %q", domain)
	}
	if domain == "" {
		domain = DomainAll
	}
	var sqlDriver string
	switch driver {
	case "sqlite", "sqlite3":
		driver, sqlDriver = "sqlite", "sqlite"
		if !strings.Contains(dsn, "?") {
			dsn += "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
		}
	case "postgres", "postgresql", "pgx":
		driver, sqlDriver = "postgres", "pgx"
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	db, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		return nil, err
	}
	if driver == "sqlite" {
		// SQLite allows one writer; a small pool avoids lock contention.
		db.SetMaxOpenConns(4)
	} else {
		db.SetMaxOpenConns(16)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, err
	}
	d := &Database{DB: db, driver: driver, domain: domain}
	// Migrations can rewrite large tables on upgrade, so they don't share the
	// short connection-check timeout.
	if err := d.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

// Domain returns the database domain ("all", "market", "contracts",
// "industry" or "combat").
func (d *Database) Domain() string {
	if d.domain == "" {
		return DomainAll
	}
	return d.domain
}

func (d *Database) isDomain(domain string) bool {
	cur := d.Domain()
	return cur == DomainAll || cur == domain
}

// Close gracefully closes the database connection pool.
func (d *Database) Close() error { return d.DB.Close() }

// Driver returns "sqlite" or "postgres".
func (d *Database) Driver() string { return d.driver }

// Ping verifies that the database is reachable.
func (d *Database) Ping(ctx context.Context) error { return d.DB.PingContext(ctx) }

// rebind converts '?' placeholders into '$n' for PostgreSQL.
func (d *Database) rebind(q string) string {
	if d.driver != "postgres" {
		return q
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(q[i])
	}
	return b.String()
}

func (d *Database) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(ctx, d.rebind(q), args...)
}

func (d *Database) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(ctx, d.rebind(q), args...)
}

func (d *Database) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(ctx, d.rebind(q), args...)
}

// SchemaSQL renders the schema for the given dialect. database/schema.sql in
// the repository is the PostgreSQL rendering of this.
func SchemaSQL(driver string) string {
	return strings.ReplaceAll(schemaTemplate+contractSchema+economicsSchema+featureSchemaSQL()+industrySchemaSQL+combatSchemaSQL, "{{AUTOID}}", schemaAutoID(driver))
}

// Dates are stored as ISO-8601 TEXT ('YYYY-MM-DD', timestamps in RFC3339) so
// the same queries (e.g. substr(day,1,7) for months) work on both engines.
const schemaTemplate = `
CREATE TABLE IF NOT EXISTS regions (
    region_id          INTEGER PRIMARY KEY,
    name               TEXT NOT NULL,
    space_class        TEXT NOT NULL,
    description        TEXT,
    active_orders      INTEGER NOT NULL DEFAULT 0,
    active_types       INTEGER NOT NULL DEFAULT 0,
    last_snapshot_day  TEXT,
    last_snapshot_at   TEXT
);

CREATE TABLE IF NOT EXISTS market_groups (
    market_group_id INTEGER PRIMARY KEY,
    parent_id       INTEGER,
    name            TEXT NOT NULL,
    description     TEXT,
    has_types       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_market_groups_parent ON market_groups (parent_id);

CREATE TABLE IF NOT EXISTS types (
    type_id          INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    market_group_id  INTEGER,
    volume           DOUBLE PRECISION,
    packaged_volume  DOUBLE PRECISION,
    description      TEXT,
    details_at       TEXT,
    average_price    DOUBLE PRECISION,
    adjusted_price   DOUBLE PRECISION
);
CREATE INDEX IF NOT EXISTS idx_types_group ON types (market_group_id);

-- Daily aggregated order book per region/type (one row per day, last write wins).
CREATE TABLE IF NOT EXISTS market_snapshots (
    region_id    INTEGER NOT NULL,
    type_id      INTEGER NOT NULL,
    day          TEXT NOT NULL,
    sell_min     DOUBLE PRECISION,
    sell_p5      DOUBLE PRECISION,
    buy_max      DOUBLE PRECISION,
    buy_p5       DOUBLE PRECISION,
    sell_volume  BIGINT NOT NULL DEFAULT 0,
    buy_volume   BIGINT NOT NULL DEFAULT 0,
    sell_orders  INTEGER NOT NULL DEFAULT 0,
    buy_orders   INTEGER NOT NULL DEFAULT 0,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (region_id, type_id, day)
);
CREATE INDEX IF NOT EXISTS idx_snapshots_type ON market_snapshots (type_id, day);

-- Daily trade history from ESI (/markets/{region}/history).
CREATE TABLE IF NOT EXISTS market_history (
    region_id    INTEGER NOT NULL,
    type_id      INTEGER NOT NULL,
    day          TEXT NOT NULL,
    average      DOUBLE PRECISION NOT NULL,
    highest      DOUBLE PRECISION NOT NULL,
    lowest       DOUBLE PRECISION NOT NULL,
    volume       BIGINT NOT NULL,
    order_count  BIGINT NOT NULL,
    outlier      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (region_id, type_id, day)
);
CREATE INDEX IF NOT EXISTS idx_history_type ON market_history (type_id, day);

CREATE TABLE IF NOT EXISTS history_status (
    region_id   INTEGER NOT NULL,
    type_id     INTEGER NOT NULL,
    fetched_at  TEXT NOT NULL,
    row_count   INTEGER NOT NULL,
    PRIMARY KEY (region_id, type_id)
);

CREATE TABLE IF NOT EXISTS tracked_types (
    type_id   INTEGER PRIMARY KEY,
    source    TEXT NOT NULL,
    added_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS job_runs (
    id           {{AUTOID}},
    job          TEXT NOT NULL,
    started_at   TEXT NOT NULL,
    finished_at  TEXT,
    status       TEXT NOT NULL,
    items        INTEGER NOT NULL DEFAULT 0,
    errors       INTEGER NOT NULL DEFAULT 0,
    message      TEXT
);
CREATE INDEX IF NOT EXISTS idx_job_runs_job ON job_runs (job, started_at);

CREATE TABLE IF NOT EXISTS ingest_errors (
    id       {{AUTOID}},
    run_id   BIGINT,
    job      TEXT NOT NULL,
    at       TEXT NOT NULL,
    context  TEXT,
    message  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alerts (
    id             {{AUTOID}},
    type_id        INTEGER NOT NULL,
    location_id    INTEGER NOT NULL,
    metric         TEXT NOT NULL,
    op             TEXT NOT NULL,
    threshold      DOUBLE PRECISION NOT NULL,
    note           TEXT,
    created_at     TEXT NOT NULL,
    triggered      INTEGER NOT NULL DEFAULT 0,
    triggered_at   TEXT,
    last_value     DOUBLE PRECISION,
    checked_at     TEXT
);

-- Monthly averages of the daily order-book snapshots. Kept forever, so every
-- item has month-over-month data even without ESI trade history, and long
-- after the daily snapshots are pruned.
CREATE TABLE IF NOT EXISTS snapshot_monthly (
    region_id    INTEGER NOT NULL,
    type_id      INTEGER NOT NULL,
    month        TEXT NOT NULL,
    sell_p5      DOUBLE PRECISION,
    buy_max      DOUBLE PRECISION,
    sell_volume  DOUBLE PRECISION,
    days         INTEGER NOT NULL,
    PRIMARY KEY (region_id, type_id, month)
);

CREATE TABLE IF NOT EXISTS kv (
    k  TEXT PRIMARY KEY,
    v  TEXT NOT NULL
);
`

// ensureColumn adds a column to an existing table when an older database
// predates it. Table and column names are internal constants, never user input.
func (d *Database) ensureColumn(ctx context.Context, table, column, def string) error {
	if _, err := d.DB.ExecContext(ctx, fmt.Sprintf(`SELECT %s FROM %s LIMIT 0`, column, table)); err == nil {
		return nil
	}
	if _, err := d.DB.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, def)); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

func (d *Database) migrate(ctx context.Context) error {
	for _, stmt := range strings.Split(SchemaSQLFor(d.Domain(), d.driver), ";") {
		if s := strings.TrimSpace(stmt); s != "" {
			if _, err := d.DB.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("%w\n%s", err, s)
			}
		}
	}
	// Columns added after the first release.
	if d.isDomain(DomainMarket) {
		if _, err := d.DB.ExecContext(ctx, `SELECT outlier FROM market_history LIMIT 0`); err != nil {
			if _, err := d.DB.ExecContext(ctx, `ALTER TABLE market_history ADD COLUMN outlier INTEGER NOT NULL DEFAULT 0`); err != nil {
				return fmt.Errorf("add outlier column: %w", err)
			}
		}
	}
	for _, col := range []struct{ name, def string }{
		{"group_name", "TEXT NOT NULL DEFAULT ''"},
		{"category_name", "TEXT NOT NULL DEFAULT ''"},
		{"meta_level", "INTEGER NOT NULL DEFAULT 0"},
		{"market_group_id", "INTEGER NOT NULL DEFAULT 0"},
		{"special_edition", "INTEGER NOT NULL DEFAULT 0"},
		{"time_bonus_per_level", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
	} {
		if err := d.ensureColumn(ctx, "sde_types", col.name, col.def); err != nil {
			return err
		}
	}
	if d.isDomain(DomainMarket) {
		for _, col := range []struct{ name, def string }{
			{"best_buy_region_id", "INTEGER NOT NULL DEFAULT 0"}, {"best_buy_region_name", "TEXT NOT NULL DEFAULT ''"},
			{"best_buy_price", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
			{"best_sell_region_id", "INTEGER NOT NULL DEFAULT 0"},
			{"best_sell_region_name", "TEXT NOT NULL DEFAULT ''"},
			{"best_sell_price", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
			{"cross_region_gap_pct", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
			{"predicted_gap_pct", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
		} {
			if err := d.ensureColumn(ctx, "type_predictions", col.name, col.def); err != nil {
				return err
			}
		}
		if err := d.recomputeOutliersOnce(ctx); err != nil {
			return err
		}
	}
	if d.isDomain(DomainIndustry) {
		for _, col := range []struct{ name, def string }{
			{"sell_volume", "BIGINT NOT NULL DEFAULT 0"},
			{"buy_volume", "BIGINT NOT NULL DEFAULT 0"},
			{"liquidity_score", "DOUBLE PRECISION NOT NULL DEFAULT 0"},
		} {
			if err := d.ensureColumn(ctx, "industry_opportunities", col.name, col.def); err != nil {
				return err
			}
		}
	}
	if d.isDomain(DomainMarket) {
		// Interrupted runs from a previous process are marked as aborted.
		if _, err := d.exec(ctx, `UPDATE job_runs SET status='aborted', finished_at=? WHERE status='running'`, nowStr()); err != nil {
			return err
		}
	}
	return nil
}

// TruncateUTF8 cuts s to at most n bytes without splitting a UTF-8 character
// (PostgreSQL rejects invalid UTF-8). It delegates to the shared helper and is
// kept as a service-level export for callers in the API package.
func TruncateUTF8(s string, n int) string { return textutil.TruncateBytes(s, n) }

func nowStr() string { return time.Now().UTC().Format(time.RFC3339) }

// placeholders returns "?,?,?" with n entries.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func intsToArgs(ids []int) []any {
	args := make([]any, len(ids))
	for i, v := range ids {
		args[i] = v
	}
	return args
}

// ---------------------------------------------------------------------------
// Key/value

func (d *Database) GetKV(ctx context.Context, k string) (string, error) {
	var v string
	err := d.queryRow(ctx, `SELECT v FROM kv WHERE k=?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (d *Database) SetKV(ctx context.Context, k, v string) error {
	_, err := d.exec(ctx, `INSERT INTO kv (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// ---------------------------------------------------------------------------
// Regions

type Region struct {
	RegionID        int    `json:"region_id"`
	Name            string `json:"name"`
	SpaceClass      string `json:"space_class"`
	Description     string `json:"description,omitempty"`
	ActiveOrders    int    `json:"active_orders"`
	ActiveTypes     int    `json:"active_types"`
	LastSnapshotDay string `json:"last_snapshot_day,omitempty"`
	LastSnapshotAt  string `json:"last_snapshot_at,omitempty"`
}

func (d *Database) UpsertRegion(ctx context.Context, r Region) error {
	if err := d.upsertRegionLocal(ctx, r); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "regions", func(peer *Database) error {
		return peer.upsertRegionLocal(ctx, r)
	})
}

func (d *Database) upsertRegionLocal(ctx context.Context, r Region) error {
	_, err := d.exec(ctx, `INSERT INTO regions (region_id, name, space_class, description) VALUES (?,?,?,?)
		ON CONFLICT (region_id) DO UPDATE SET name=excluded.name, space_class=excluded.space_class, description=excluded.description`,
		r.RegionID, r.Name, r.SpaceClass, r.Description)
	return err
}

// SetRegionClass updates a region's space class.
func (d *Database) SetRegionClass(ctx context.Context, regionID int, class string) error {
	if err := d.setRegionClassLocal(ctx, regionID, class); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "regions", func(peer *Database) error {
		return peer.setRegionClassLocal(ctx, regionID, class)
	})
}

func (d *Database) setRegionClassLocal(ctx context.Context, regionID int, class string) error {
	_, err := d.exec(ctx, `UPDATE regions SET space_class=? WHERE region_id=?`, class, regionID)
	return err
}

func (d *Database) ListRegions(ctx context.Context) ([]Region, error) {
	rows, err := d.query(ctx, `SELECT region_id, name, space_class, COALESCE(active_orders,0), COALESCE(active_types,0),
		COALESCE(last_snapshot_day,''), COALESCE(last_snapshot_at,'') FROM regions ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Region
	for rows.Next() {
		var r Region
		if err := rows.Scan(&r.RegionID, &r.Name, &r.SpaceClass, &r.ActiveOrders, &r.ActiveTypes, &r.LastSnapshotDay, &r.LastSnapshotAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *Database) SetRegionSnapshotMeta(ctx context.Context, regionID int, day string, orders, types int) error {
	at := nowStr()
	if err := d.setRegionSnapshotMetaLocal(ctx, regionID, day, at, orders, types); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "regions", func(peer *Database) error {
		return peer.setRegionSnapshotMetaLocal(ctx, regionID, day, at, orders, types)
	})
}

func (d *Database) setRegionSnapshotMetaLocal(ctx context.Context, regionID int, day, at string, orders, types int) error {
	_, err := d.exec(ctx, `UPDATE regions SET last_snapshot_day=?, last_snapshot_at=?, active_orders=?, active_types=? WHERE region_id=?`,
		day, at, orders, types, regionID)
	return err
}

// ---------------------------------------------------------------------------
// Market groups & types

type MarketGroup struct {
	MarketGroupID int    `json:"id"`
	ParentID      *int   `json:"parent_id"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	HasTypes      bool   `json:"has_types"`
}

type Type struct {
	TypeID         int      `json:"type_id"`
	Name           string   `json:"name"`
	MarketGroupID  *int     `json:"market_group_id"`
	Volume         *float64 `json:"volume,omitempty"`
	PackagedVolume *float64 `json:"packaged_volume,omitempty"`
	Description    string   `json:"description,omitempty"`
	AveragePrice   *float64 `json:"average_price,omitempty"`
	AdjustedPrice  *float64 `json:"adjusted_price,omitempty"`
	DetailsAt      string   `json:"-"`
}

func (d *Database) UpsertMarketGroups(ctx context.Context, groups []MarketGroup) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO market_groups (market_group_id, parent_id, name, description, has_types)
		VALUES (?,?,?,?,?) ON CONFLICT (market_group_id) DO UPDATE SET parent_id=excluded.parent_id, name=excluded.name,
		description=excluded.description, has_types=excluded.has_types`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, g := range groups {
		ht := 0
		if g.HasTypes {
			ht = 1
		}
		if _, err := stmt.ExecContext(ctx, g.MarketGroupID, g.ParentID, g.Name, g.Description, ht); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *Database) ListMarketGroups(ctx context.Context) ([]MarketGroup, error) {
	rows, err := d.query(ctx, `SELECT market_group_id, parent_id, name, COALESCE(description,''), has_types FROM market_groups ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MarketGroup
	for rows.Next() {
		var g MarketGroup
		var parent sql.NullInt64
		var ht int
		if err := rows.Scan(&g.MarketGroupID, &parent, &g.Name, &g.Description, &ht); err != nil {
			return nil, err
		}
		if parent.Valid {
			p := int(parent.Int64)
			g.ParentID = &p
		}
		g.HasTypes = ht != 0
		out = append(out, g)
	}
	return out, rows.Err()
}

// UpsertTypeNames stores type names and market group membership.
func (d *Database) UpsertTypeNames(ctx context.Context, types []Type) error {
	if err := d.upsertTypeNamesLocal(ctx, types); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "types", func(peer *Database) error {
		return peer.upsertTypeNamesLocal(ctx, types)
	})
}

func (d *Database) upsertTypeNamesLocal(ctx context.Context, types []Type) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO types (type_id, name, market_group_id) VALUES (?,?,?)
		ON CONFLICT (type_id) DO UPDATE SET name=excluded.name, market_group_id=excluded.market_group_id`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, t := range types {
		if _, err := stmt.ExecContext(ctx, t.TypeID, t.Name, t.MarketGroupID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *Database) UpdateTypeDetails(ctx context.Context, t Type) error {
	at := nowStr()
	if err := d.updateTypeDetailsLocal(ctx, t, at); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "types", func(peer *Database) error {
		return peer.updateTypeDetailsLocal(ctx, t, at)
	})
}

func (d *Database) updateTypeDetailsLocal(ctx context.Context, t Type, at string) error {
	_, err := d.exec(ctx, `INSERT INTO types (type_id, name, market_group_id, volume, packaged_volume, description, details_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT (type_id) DO UPDATE SET name=excluded.name, volume=excluded.volume,
		packaged_volume=excluded.packaged_volume, description=excluded.description, details_at=excluded.details_at,
		market_group_id=COALESCE(types.market_group_id, excluded.market_group_id)`,
		t.TypeID, t.Name, t.MarketGroupID, t.Volume, t.PackagedVolume, t.Description, at)
	return err
}

// UpdateTypePrices stores CCP's global average/adjusted prices.
func (d *Database) UpdateTypePrices(ctx context.Context, prices map[int][2]float64) error {
	if err := d.updateTypePricesLocal(ctx, prices); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "types", func(peer *Database) error {
		return peer.updateTypePricesLocal(ctx, prices)
	})
}

func (d *Database) updateTypePricesLocal(ctx context.Context, prices map[int][2]float64) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, d.rebind(`UPDATE types SET average_price=?, adjusted_price=? WHERE type_id=?`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for id, p := range prices {
		if _, err := stmt.ExecContext(ctx, p[0], p[1], id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const typeCols = `type_id, name, market_group_id, volume, packaged_volume, COALESCE(description,''), average_price, adjusted_price, COALESCE(details_at,'')`

func scanType(sc interface{ Scan(...any) error }) (Type, error) {
	var t Type
	var mg sql.NullInt64
	var vol, pvol, avg, adj sql.NullFloat64
	err := sc.Scan(&t.TypeID, &t.Name, &mg, &vol, &pvol, &t.Description, &avg, &adj, &t.DetailsAt)
	if mg.Valid {
		v := int(mg.Int64)
		t.MarketGroupID = &v
	}
	t.Volume = nullF(vol)
	t.PackagedVolume = nullF(pvol)
	t.AveragePrice = nullF(avg)
	t.AdjustedPrice = nullF(adj)
	return t, err
}

func nullF(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

func (d *Database) GetType(ctx context.Context, id int) (*Type, error) {
	t, err := scanType(d.queryRow(ctx, `SELECT `+typeCols+` FROM types WHERE type_id=?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (d *Database) GetTypes(ctx context.Context, ids []int) (map[int]Type, error) {
	out := map[int]Type{}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		chunk := ids[start:end]
		rows, err := d.query(ctx, `SELECT `+typeCols+` FROM types WHERE type_id IN (`+placeholders(len(chunk))+`)`, intsToArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanType(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[t.TypeID] = t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SearchTypes finds market types by name: prefix matches first, then substrings.
func (d *Database) SearchTypes(ctx context.Context, q string, limit int) ([]Type, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil, nil
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	rows, err := d.query(ctx, `SELECT `+typeCols+` FROM types
		WHERE market_group_id IS NOT NULL AND LOWER(name) LIKE ? ESCAPE '\'
		ORDER BY CASE WHEN LOWER(name) = ? THEN 0 WHEN LOWER(name) LIKE ? ESCAPE '\' THEN 1 ELSE 2 END, LENGTH(name), name
		LIMIT ?`, "%"+esc+"%", q, esc+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Type
	for rows.Next() {
		t, err := scanType(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TypesByNames resolves exact item names (case-insensitive) to market types,
// keyed by lower-case name.
func (d *Database) TypesByNames(ctx context.Context, names []string) (map[string]Type, error) {
	seen := map[string]bool{}
	var keys []any
	for _, n := range names {
		k := strings.ToLower(strings.TrimSpace(n))
		if k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	out := map[string]Type{}
	for start := 0; start < len(keys); start += 500 {
		chunk := keys[start:min(start+500, len(keys))]
		rows, err := d.query(ctx, `SELECT `+typeCols+` FROM types
			WHERE market_group_id IS NOT NULL AND LOWER(name) IN (`+placeholders(len(chunk))+`)`, chunk...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanType(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[strings.ToLower(t.Name)] = t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// TypesInGroups lists all types belonging to the given market groups.
func (d *Database) TypesInGroups(ctx context.Context, groupIDs []int) ([]Type, error) {
	var out []Type
	for start := 0; start < len(groupIDs); start += 500 {
		end := min(start+500, len(groupIDs))
		chunk := groupIDs[start:end]
		rows, err := d.query(ctx, `SELECT `+typeCols+` FROM types WHERE market_group_id IN (`+placeholders(len(chunk))+`) ORDER BY name`, intsToArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanType(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Order book snapshots

type Snapshot struct {
	RegionID   int      `json:"region_id"`
	TypeID     int      `json:"type_id"`
	Day        string   `json:"day"`
	SellMin    *float64 `json:"sell_min"`
	SellP5     *float64 `json:"sell_p5"`
	BuyMax     *float64 `json:"buy_max"`
	BuyP5      *float64 `json:"buy_p5"`
	SellVolume int64    `json:"sell_volume"`
	BuyVolume  int64    `json:"buy_volume"`
	SellOrders int      `json:"sell_orders"`
	BuyOrders  int      `json:"buy_orders"`
	UpdatedAt  string   `json:"updated_at"`
}

// ReplaceSnapshot atomically replaces a region's snapshot rows for a day.
func (d *Database) ReplaceSnapshot(ctx context.Context, regionID int, day string, rows []Snapshot) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM market_snapshots WHERE region_id=? AND day=?`), regionID, day); err != nil {
		return err
	}
	const cols = 12
	const batch = 400
	now := nowStr()
	for start := 0; start < len(rows); start += batch {
		end := min(start+batch, len(rows))
		chunk := rows[start:end]
		var sb strings.Builder
		sb.WriteString(`INSERT INTO market_snapshots (region_id, type_id, day, sell_min, sell_p5, buy_max, buy_p5,
			sell_volume, buy_volume, sell_orders, buy_orders, updated_at) VALUES `)
		args := make([]any, 0, len(chunk)*cols)
		for i, r := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(" + placeholders(cols) + ")")
			args = append(args, regionID, r.TypeID, day, r.SellMin, r.SellP5, r.BuyMax, r.BuyP5,
				r.SellVolume, r.BuyVolume, r.SellOrders, r.BuyOrders, now)
		}
		if _, err := tx.ExecContext(ctx, d.rebind(sb.String()), args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const snapCols = `s.region_id, s.type_id, s.day, s.sell_min, s.sell_p5, s.buy_max, s.buy_p5, s.sell_volume, s.buy_volume, s.sell_orders, s.buy_orders, s.updated_at`

func scanSnapshots(rows *sql.Rows) ([]Snapshot, error) {
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		var s Snapshot
		var smin, sp5, bmax, bp5 sql.NullFloat64
		if err := rows.Scan(&s.RegionID, &s.TypeID, &s.Day, &smin, &sp5, &bmax, &bp5, &s.SellVolume, &s.BuyVolume,
			&s.SellOrders, &s.BuyOrders, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.SellMin, s.SellP5, s.BuyMax, s.BuyP5 = nullF(smin), nullF(sp5), nullF(bmax), nullF(bp5)
		out = append(out, s)
	}
	return out, rows.Err()
}

// CurrentSnapshotsForType returns the latest snapshot of a type in every region.
func (d *Database) CurrentSnapshotsForType(ctx context.Context, typeID int) ([]Snapshot, error) {
	rows, err := d.query(ctx, `SELECT `+snapCols+` FROM market_snapshots s
		JOIN regions r ON r.region_id = s.region_id AND r.last_snapshot_day = s.day
		WHERE s.type_id=?`, typeID)
	if err != nil {
		return nil, err
	}
	return scanSnapshots(rows)
}

// CurrentSnapshotsForTypes returns the latest snapshot of many types, optionally
// restricted to some regions (nil = all).
func (d *Database) CurrentSnapshotsForTypes(ctx context.Context, typeIDs, regionIDs []int) ([]Snapshot, error) {
	var out []Snapshot
	// Hub station ids are served from their own latest day.
	var plain []int
	for _, id := range regionIDs {
		if _, ok := HubByID(id); !ok {
			plain = append(plain, id)
			continue
		}
		for start := 0; start < len(typeIDs); start += 500 {
			part, err := d.CurrentHubSnapshots(ctx, id, typeIDs[start:min(start+500, len(typeIDs))])
			if err != nil {
				return nil, err
			}
			out = append(out, part...)
		}
	}
	if len(regionIDs) > 0 && len(plain) == 0 {
		return out, nil
	}
	regionIDs = plain
	for start := 0; start < len(typeIDs); start += 500 {
		end := min(start+500, len(typeIDs))
		chunk := typeIDs[start:end]
		q := `SELECT ` + snapCols + ` FROM market_snapshots s
			JOIN regions r ON r.region_id = s.region_id AND r.last_snapshot_day = s.day
			WHERE s.type_id IN (` + placeholders(len(chunk)) + `)`
		args := intsToArgs(chunk)
		if len(regionIDs) > 0 {
			q += ` AND s.region_id IN (` + placeholders(len(regionIDs)) + `)`
			args = append(args, intsToArgs(regionIDs)...)
		}
		rows, err := d.query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		part, err := scanSnapshots(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

// CurrentSnapshotsForRegion returns all latest snapshot rows for a region.
func (d *Database) CurrentSnapshotsForRegion(ctx context.Context, regionID int) ([]Snapshot, error) {
	rows, err := d.query(ctx, `SELECT `+snapCols+` FROM market_snapshots s
		JOIN regions r ON r.region_id = s.region_id AND r.last_snapshot_day = s.day
		WHERE s.region_id=?`, regionID)
	if err != nil {
		return nil, err
	}
	return scanSnapshots(rows)
}

// ---------------------------------------------------------------------------
// Trade hub stations. Their order books are stored in market_snapshots keyed
// by station id (60xxxxxx, never colliding with region ids 10xxxxxx/11xxxxxx);
// because hubs are not in the regions table, region queries ignore them.

type Hub struct {
	StationID int    `json:"station_id"`
	Name      string `json:"name"`
	Short     string `json:"short"`
	RegionID  int    `json:"region_id"`
	SystemID  int    `json:"system_id"`
	LastDay   string `json:"last_day,omitempty"`
}

// Hubs are the five empire trade hubs.
var Hubs = []Hub{
	{StationID: 60003760, Short: "Jita 4-4", Name: "Jita IV - Moon 4 - Caldari Navy Assembly Plant", RegionID: 10000002, SystemID: 30000142},
	{StationID: 60008494, Short: "Amarr VIII", Name: "Amarr VIII (Oris) - Emperor Family Academy", RegionID: 10000043, SystemID: 30002187},
	{StationID: 60011866, Short: "Dodixie", Name: "Dodixie IX - Moon 20 - Federation Navy Assembly Plant", RegionID: 10000032, SystemID: 30002659},
	{StationID: 60004588, Short: "Rens", Name: "Rens VI - Moon 8 - Brutor Tribe Treasury", RegionID: 10000030, SystemID: 30002510},
	{StationID: 60005686, Short: "Hek", Name: "Hek VIII - Moon 12 - Boundless Creation Factory", RegionID: 10000042, SystemID: 30002053},
}

// ReferenceHub is Jita 4-4.
const ReferenceHub = 60003760

// HubByID returns the hub with the given station id.
func HubByID(id int) (Hub, bool) {
	for _, h := range Hubs {
		if h.StationID == id {
			return h, true
		}
	}
	return Hub{}, false
}

// HubsWithDays returns the hub list with the latest stored snapshot day.
func (d *Database) HubsWithDays(ctx context.Context) ([]Hub, error) {
	out := make([]Hub, len(Hubs))
	copy(out, Hubs)
	for i := range out {
		var day sql.NullString
		if err := d.queryRow(ctx, `SELECT MAX(day) FROM market_snapshots WHERE region_id=?`, out[i].StationID).Scan(&day); err != nil {
			return nil, err
		}
		out[i].LastDay = day.String
	}
	return out, nil
}

// CurrentHubSnapshots returns the latest snapshot rows of one hub station,
// optionally limited to some types.
func (d *Database) CurrentHubSnapshots(ctx context.Context, stationID int, typeIDs []int) ([]Snapshot, error) {
	q := `SELECT ` + snapCols + ` FROM market_snapshots s WHERE s.region_id=?
		AND s.day = (SELECT MAX(day) FROM market_snapshots WHERE region_id=?)`
	args := []any{stationID, stationID}
	if len(typeIDs) > 0 {
		q += ` AND s.type_id IN (` + placeholders(len(typeIDs)) + `)`
		args = append(args, intsToArgs(typeIDs)...)
	}
	rows, err := d.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanSnapshots(rows)
}

// CurrentBook returns the latest snapshot of a region or hub station.
func (d *Database) CurrentBook(ctx context.Context, id int) ([]Snapshot, error) {
	if _, ok := HubByID(id); ok {
		return d.CurrentHubSnapshots(ctx, id, nil)
	}
	return d.CurrentSnapshotsForRegion(ctx, id)
}

// SnapshotSeries returns daily snapshots of a type since fromDay.
func (d *Database) SnapshotSeries(ctx context.Context, typeID int, regionIDs []int, fromDay string) ([]Snapshot, error) {
	q := `SELECT ` + snapCols + ` FROM market_snapshots s WHERE s.type_id=? AND s.day>=?`
	args := []any{typeID, fromDay}
	if len(regionIDs) > 0 {
		q += ` AND s.region_id IN (` + placeholders(len(regionIDs)) + `)`
		args = append(args, intsToArgs(regionIDs)...)
	}
	rows, err := d.query(ctx, q+` ORDER BY s.day`, args...)
	if err != nil {
		return nil, err
	}
	return scanSnapshots(rows)
}

func (d *Database) PruneSnapshots(ctx context.Context, keepDays int) (int64, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -keepDays).Format("2006-01-02")
	months, err := d.monthsBefore(ctx, cutoff)
	if err != nil {
		return 0, err
	}
	// Roll up any month whose daily snapshots are about to be pruned so the
	// monthly history survives even if the scheduled rollup missed it.
	if len(months) > 0 {
		if _, err := d.RollupSnapshots(ctx, months); err != nil {
			return 0, fmt.Errorf("rollup before prune: %w", err)
		}
	}
	res, err := d.exec(ctx, `DELETE FROM market_snapshots WHERE day < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (d *Database) monthsBefore(ctx context.Context, cutoff string) ([]string, error) {
	rows, err := d.query(ctx, `SELECT DISTINCT substr(day,1,7) FROM market_snapshots WHERE day < ? ORDER BY 1`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var months []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		months = append(months, m)
	}
	return months, rows.Err()
}

// ---------------------------------------------------------------------------
// History

type HistoryRow struct {
	RegionID   int     `json:"region_id"`
	TypeID     int     `json:"type_id"`
	Day        string  `json:"day"`
	Average    float64 `json:"average"`
	Highest    float64 `json:"highest"`
	Lowest     float64 `json:"lowest"`
	Volume     int64   `json:"volume"`
	OrderCount int64   `json:"order_count"`
	Outlier    bool    `json:"outlier,omitempty"`
}

// MarkOutliers flags days whose average price is wildly off the local trend:
// more than 3x away from the volume-weighted median of the surrounding ±15
// days. Thin markets regularly print absurd trades (a ship "sold" for 1% of
// its value, or units dumped into a scam buy order at 100x) that would
// otherwise wreck monthly averages. Weighting by volume keeps the median on
// the price where real volume trades even when the series is bimodal.
// rows must be sorted by day.
func MarkOutliers(rows []HistoryRow) {
	const window, factor = 15, 3.0
	type pv struct {
		p float64
		v int64
	}
	buf := make([]pv, 0, 2*window+1)
	for i := range rows {
		rows[i].Outlier = false
		if rows[i].Average <= 0 {
			continue
		}
		buf = buf[:0]
		var total int64
		for j := max(0, i-window); j <= min(len(rows)-1, i+window); j++ {
			if rows[j].Average > 0 {
				v := max(rows[j].Volume, 1)
				buf = append(buf, pv{rows[j].Average, v})
				total += v
			}
		}
		if len(buf) < 5 {
			continue
		}
		sort.Slice(buf, func(a, b int) bool { return buf[a].p < buf[b].p })
		var acc int64
		med := buf[len(buf)-1].p
		for _, x := range buf {
			acc += x.v
			if acc*2 >= total {
				med = x.p
				break
			}
		}
		if rows[i].Average > med*factor || rows[i].Average < med/factor {
			rows[i].Outlier = true
		}
	}
}

// ReplaceHistory replaces stored history of (region, type) with fresh rows and
// records the fetch time. An empty row set means the upstream reported no
// history (empty body or 404): stale rows for that pair are cleared and
// history_status is refreshed so the old series is not served as current.
func (d *Database) ReplaceHistory(ctx context.Context, regionID, typeID int, rows []HistoryRow) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(rows) == 0 {
		if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM market_history WHERE region_id=? AND type_id=?`),
			regionID, typeID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO history_status (region_id, type_id, fetched_at, row_count) VALUES (?,?,?,?)
			ON CONFLICT (region_id, type_id) DO UPDATE SET fetched_at=excluded.fetched_at, row_count=excluded.row_count`),
			regionID, typeID, nowStr(), 0); err != nil {
			return err
		}
		return tx.Commit()
	}
	// ESI returns ~13 months; keep older rows we already have.
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM market_history WHERE region_id=? AND type_id=? AND day>=?`),
		regionID, typeID, rows[0].Day); err != nil {
		return err
	}
	const cols = 9
	const batch = 400
	for start := 0; start < len(rows); start += batch {
		end := min(start+batch, len(rows))
		var sb strings.Builder
		sb.WriteString(`INSERT INTO market_history (region_id, type_id, day, average, highest, lowest, volume, order_count, outlier) VALUES `)
		args := make([]any, 0, (end-start)*cols)
		for i, r := range rows[start:end] {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(" + placeholders(cols) + ")")
			out := 0
			if r.Outlier {
				out = 1
			}
			args = append(args, regionID, typeID, r.Day, r.Average, r.Highest, r.Lowest, r.Volume, r.OrderCount, out)
		}
		if _, err := tx.ExecContext(ctx, d.rebind(sb.String()), args...); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO history_status (region_id, type_id, fetched_at, row_count) VALUES (?,?,?,?)
		ON CONFLICT (region_id, type_id) DO UPDATE SET fetched_at=excluded.fetched_at, row_count=excluded.row_count`),
		regionID, typeID, nowStr(), len(rows)); err != nil {
		return err
	}
	if err := d.recomputePairOutliers(ctx, tx, regionID, typeID); err != nil {
		return err
	}
	return tx.Commit()
}

// recomputePairOutliers recalculates outlier flags across the retained series
// of one (region, type) pair after a refresh.
func (d *Database) recomputePairOutliers(ctx context.Context, tx *sql.Tx, regionID, typeID int) error {
	rows, err := tx.QueryContext(ctx, d.rebind(`SELECT day, average, volume, outlier FROM market_history WHERE region_id=? AND type_id=? ORDER BY day`),
		regionID, typeID)
	if err != nil {
		return err
	}
	var series []HistoryRow
	old := map[string]bool{}
	for rows.Next() {
		var h HistoryRow
		var out int
		if err := rows.Scan(&h.Day, &h.Average, &h.Volume, &out); err != nil {
			rows.Close()
			return err
		}
		h.Outlier = out != 0
		old[h.Day] = h.Outlier
		series = append(series, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(series) == 0 {
		return nil
	}
	MarkOutliers(series)
	for _, h := range series {
		if h.Outlier == old[h.Day] {
			continue
		}
		out := 0
		if h.Outlier {
			out = 1
		}
		if _, err := tx.ExecContext(ctx, d.rebind(`UPDATE market_history SET outlier=? WHERE region_id=? AND type_id=? AND day=?`),
			out, regionID, typeID, h.Day); err != nil {
			return err
		}
	}
	return nil
}

// HistoryFetchedAt returns region_id -> fetched time for a type.
func (d *Database) HistoryFetchedAt(ctx context.Context, typeID int) (map[int]time.Time, error) {
	rows, err := d.query(ctx, `SELECT region_id, fetched_at FROM history_status WHERE type_id=?`, typeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]time.Time{}
	for rows.Next() {
		var rid int
		var at string
		if err := rows.Scan(&rid, &at); err != nil {
			return nil, err
		}
		t, _ := time.Parse(time.RFC3339, at)
		out[rid] = t
	}
	return out, rows.Err()
}

// HistoryFetchedAtRegion returns type_id -> fetched time for types in a region.
func (d *Database) HistoryFetchedAtRegion(ctx context.Context, regionID int, typeIDs []int) (map[int]time.Time, error) {
	out := map[int]time.Time{}
	for start := 0; start < len(typeIDs); start += 500 {
		end := min(start+500, len(typeIDs))
		chunk := typeIDs[start:end]
		rows, err := d.query(ctx, `SELECT type_id, fetched_at FROM history_status WHERE region_id=? AND type_id IN (`+placeholders(len(chunk))+`)`,
			append([]any{regionID}, intsToArgs(chunk)...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tid int
			var at string
			if err := rows.Scan(&tid, &at); err != nil {
				rows.Close()
				return nil, err
			}
			t, _ := time.Parse(time.RFC3339, at)
			out[tid] = t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *Database) History(ctx context.Context, typeID int, regionIDs []int, fromDay string) ([]HistoryRow, error) {
	q := `SELECT region_id, type_id, day, average, highest, lowest, volume, order_count FROM market_history WHERE type_id=? AND day>=? AND outlier=0`
	args := []any{typeID, fromDay}
	if len(regionIDs) > 0 {
		q += ` AND region_id IN (` + placeholders(len(regionIDs)) + `)`
		args = append(args, intsToArgs(regionIDs)...)
	}
	rows, err := d.query(ctx, q+` ORDER BY day`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryRow
	for rows.Next() {
		var h HistoryRow
		if err := rows.Scan(&h.RegionID, &h.TypeID, &h.Day, &h.Average, &h.Highest, &h.Lowest, &h.Volume, &h.OrderCount); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// TradeStat summarises recent trade history for one type in one region.
type TradeStat struct {
	Volume int64
	ISK    float64
	Days   int
}

// RecentTrade aggregates non-outlier history since fromDay for many types in a region.
func (d *Database) RecentTrade(ctx context.Context, regionID int, typeIDs []int, fromDay string) (map[int]TradeStat, error) {
	out := map[int]TradeStat{}
	for start := 0; start < len(typeIDs); start += 500 {
		end := min(start+500, len(typeIDs))
		chunk := typeIDs[start:end]
		rows, err := d.query(ctx, `SELECT type_id, SUM(volume), SUM(average*volume), COUNT(*) FROM market_history
			WHERE region_id=? AND day>=? AND outlier=0 AND type_id IN (`+placeholders(len(chunk))+`) GROUP BY type_id`,
			append([]any{regionID, fromDay}, intsToArgs(chunk)...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var st TradeStat
			if err := rows.Scan(&id, &st.Volume, &st.ISK, &st.Days); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = st
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MonthlyStat is a monthly aggregate of daily history.
type MonthlyStat struct {
	RegionID   int     `json:"region_id"`
	TypeID     int     `json:"type_id"`
	Month      string  `json:"month"`
	AvgPrice   float64 `json:"avg_price"` // volume weighted
	Low        float64 `json:"low"`
	High       float64 `json:"high"`
	Volume     int64   `json:"volume"`
	ISKVolume  float64 `json:"isk_volume"`
	DaysTraded int     `json:"days_traded"`
	Orders     int64   `json:"orders"`
}

// Monthly aggregates history by month. typeIDs and regionIDs filter (nil = all);
// months optionally restricts to specific 'YYYY-MM' values.
func (d *Database) Monthly(ctx context.Context, typeIDs, regionIDs []int, months []string) ([]MonthlyStat, error) {
	where := []string{`outlier = 0`}
	var args []any
	if len(typeIDs) > 0 {
		where = append(where, `type_id IN (`+placeholders(len(typeIDs))+`)`)
		args = append(args, intsToArgs(typeIDs)...)
	}
	if len(regionIDs) > 0 {
		where = append(where, `region_id IN (`+placeholders(len(regionIDs))+`)`)
		args = append(args, intsToArgs(regionIDs)...)
	}
	if len(months) > 0 {
		where = append(where, `substr(day,1,7) IN (`+placeholders(len(months))+`)`)
		for _, m := range months {
			args = append(args, m)
		}
	}
	q := `SELECT region_id, type_id, substr(day,1,7) AS month,
		SUM(average*volume) AS isk, SUM(volume) AS vol, AVG(average) AS simple_avg,
		MIN(lowest), MAX(highest), COUNT(*), SUM(order_count)
		FROM market_history WHERE ` + strings.Join(where, " AND ")
	q += ` GROUP BY region_id, type_id, substr(day,1,7) ORDER BY month`
	rows, err := d.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MonthlyStat
	for rows.Next() {
		var m MonthlyStat
		var simpleAvg float64
		if err := rows.Scan(&m.RegionID, &m.TypeID, &m.Month, &m.ISKVolume, &m.Volume, &simpleAvg, &m.Low, &m.High, &m.DaysTraded, &m.Orders); err != nil {
			return nil, err
		}
		if m.Volume > 0 {
			m.AvgPrice = m.ISKVolume / float64(m.Volume)
		} else {
			m.AvgPrice = simpleAvg
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// HistoryMonths returns the distinct months present in history, newest first.
func (d *Database) HistoryMonths(ctx context.Context) ([]string, error) {
	rows, err := d.query(ctx, `SELECT DISTINCT substr(day,1,7) AS m FROM market_history ORDER BY m DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// TypesWithHistory lists types that have history in a region (or anywhere if regionID==0).
func (d *Database) TypesWithHistory(ctx context.Context, regionID int) ([]int, error) {
	q := `SELECT DISTINCT type_id FROM history_status WHERE row_count > 0`
	var args []any
	if regionID > 0 {
		q += ` AND region_id=?`
		args = append(args, regionID)
	}
	rows, err := d.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Tracked types

type TrackedType struct {
	TypeID   int    `json:"type_id"`
	Name     string `json:"name"`
	Source   string `json:"source"`
	AddedAt  string `json:"added_at"`
	Regions  int    `json:"regions_with_history"`
	LastPull string `json:"last_pull,omitempty"`
}

func (d *Database) TrackType(ctx context.Context, typeID int, source string) error {
	_, err := d.exec(ctx, `INSERT INTO tracked_types (type_id, source, added_at) VALUES (?,?,?) ON CONFLICT (type_id) DO NOTHING`,
		typeID, source, nowStr())
	return err
}

func (d *Database) UntrackType(ctx context.Context, typeID int) error {
	_, err := d.exec(ctx, `DELETE FROM tracked_types WHERE type_id=?`, typeID)
	return err
}

func (d *Database) TrackedTypes(ctx context.Context) ([]TrackedType, error) {
	rows, err := d.query(ctx, `SELECT t.type_id, COALESCE(ty.name, ''), t.source, t.added_at,
		(SELECT COUNT(*) FROM history_status h WHERE h.type_id=t.type_id AND h.row_count>0),
		COALESCE((SELECT MAX(fetched_at) FROM history_status h WHERE h.type_id=t.type_id), '')
		FROM tracked_types t LEFT JOIN types ty ON ty.type_id=t.type_id ORDER BY ty.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrackedType
	for rows.Next() {
		var t TrackedType
		if err := rows.Scan(&t.TypeID, &t.Name, &t.Source, &t.AddedAt, &t.Regions, &t.LastPull); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Job runs and ingestion errors

type JobRun struct {
	ID         int64  `json:"id"`
	Job        string `json:"job"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	Status     string `json:"status"`
	Items      int    `json:"items"`
	Errors     int    `json:"errors"`
	Message    string `json:"message,omitempty"`
}

type IngestError struct {
	ID      int64  `json:"id"`
	RunID   int64  `json:"run_id"`
	Job     string `json:"job"`
	At      string `json:"at"`
	Context string `json:"context"`
	Message string `json:"message"`
}

func (d *Database) StartRun(ctx context.Context, job string) (int64, error) {
	var id int64
	err := d.queryRow(ctx, `INSERT INTO job_runs (job, started_at, status) VALUES (?,?,'running') RETURNING id`, job, nowStr()).Scan(&id)
	return id, err
}

func (d *Database) FinishRun(ctx context.Context, id int64, status string, items, errs int, msg string) error {
	_, err := d.exec(ctx, `UPDATE job_runs SET finished_at=?, status=?, items=?, errors=?, message=? WHERE id=?`,
		nowStr(), status, items, errs, msg, id)
	return err
}

func (d *Database) UpdateRunProgress(ctx context.Context, id int64, items, errs int, msg string) error {
	_, err := d.exec(ctx, `UPDATE job_runs SET items=?, errors=?, message=? WHERE id=?`, items, errs, msg, id)
	return err
}

// AbortRuns marks the given still-running job runs as aborted (used during
// graceful shutdown when a worker does not finish within the drain timeout).
func (d *Database) AbortRuns(ctx context.Context, ids []int64, msg string) error {
	for _, id := range ids {
		if _, err := d.exec(ctx, `UPDATE job_runs SET status='aborted', finished_at=?,
			message=CASE WHEN COALESCE(message,'')='' THEN ? ELSE message END
			WHERE id=? AND status='running'`, nowStr(), textutil.TruncateBytes(msg, 300), id); err != nil {
			return err
		}
	}
	return nil
}

func scanRuns(rows *sql.Rows) ([]JobRun, error) {
	defer rows.Close()
	var out []JobRun
	for rows.Next() {
		var r JobRun
		var fin, msg sql.NullString
		if err := rows.Scan(&r.ID, &r.Job, &r.StartedAt, &fin, &r.Status, &r.Items, &r.Errors, &msg); err != nil {
			return nil, err
		}
		r.FinishedAt, r.Message = fin.String, msg.String
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *Database) RecentRuns(ctx context.Context, limit int) ([]JobRun, error) {
	rows, err := d.query(ctx, `SELECT id, job, started_at, finished_at, status, items, errors, message FROM job_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

// LastRuns returns the most recent run and most recent successful run per job.
func (d *Database) LastRuns(ctx context.Context) (last map[string]JobRun, lastOK map[string]JobRun, err error) {
	last, lastOK = map[string]JobRun{}, map[string]JobRun{}
	rows, err := d.query(ctx, `SELECT id, job, started_at, finished_at, status, items, errors, message FROM job_runs
		WHERE id IN (SELECT MAX(id) FROM job_runs GROUP BY job)`)
	if err != nil {
		return nil, nil, err
	}
	runs, err := scanRuns(rows)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range runs {
		last[r.Job] = r
	}
	rows, err = d.query(ctx, `SELECT id, job, started_at, finished_at, status, items, errors, message FROM job_runs
		WHERE id IN (SELECT MAX(id) FROM job_runs WHERE status IN ('ok','partial') GROUP BY job)`)
	if err != nil {
		return nil, nil, err
	}
	runs, err = scanRuns(rows)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range runs {
		lastOK[r.Job] = r
	}
	return last, lastOK, nil
}

func (d *Database) AddError(ctx context.Context, runID int64, job, context, msg string) error {
	msg = TruncateUTF8(msg, 1000)
	_, err := d.exec(ctx, `INSERT INTO ingest_errors (run_id, job, at, context, message) VALUES (?,?,?,?,?)`, runID, job, nowStr(), context, msg)
	return err
}

func (d *Database) RecentErrors(ctx context.Context, limit int) ([]IngestError, error) {
	rows, err := d.query(ctx, `SELECT id, COALESCE(run_id,0), job, at, COALESCE(context,''), message FROM ingest_errors ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IngestError
	for rows.Next() {
		var e IngestError
		if err := rows.Scan(&e.ID, &e.RunID, &e.Job, &e.At, &e.Context, &e.Message); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *Database) PruneErrors(ctx context.Context, keep int) error {
	_, err := d.exec(ctx, `DELETE FROM ingest_errors WHERE id <= (SELECT COALESCE(MAX(id),0) FROM ingest_errors) - ?`, keep)
	return err
}

// SizeBytes reports the on-disk size of the database (SQLite: the file plus
// its WAL; PostgreSQL: pg_database_size).
func (d *Database) SizeBytes(ctx context.Context, dsn string) (int64, error) {
	if d.driver == "postgres" {
		var n int64
		err := d.queryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&n)
		return n, err
	}
	path, _, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(path + suffix); err == nil {
			total += st.Size()
		} else if suffix == "" {
			return 0, err
		}
	}
	return total, nil
}

// Counts returns row counts of the main tables.
func (d *Database) Counts(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	for _, t := range []string{"regions", "market_groups", "types", "market_snapshots", "market_history", "tracked_types", "contracts", "contract_items"} {
		var n int64
		if err := d.queryRow(ctx, `SELECT COUNT(*) FROM `+t).Scan(&n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, nil
}

// recomputeOutliersOnce flags outliers in history stored before outlier
// detection existed.
func (d *Database) recomputeOutliersOnce(ctx context.Context) error {
	done, err := d.GetKV(ctx, "outliers_v2")
	if err != nil || done != "" {
		return err
	}
	rows, err := d.query(ctx, `SELECT region_id, type_id FROM history_status WHERE row_count > 0`)
	if err != nil {
		return err
	}
	var pairs [][2]int
	for rows.Next() {
		var p [2]int
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	for _, p := range pairs {
		hrows, err := d.query(ctx, `SELECT day, average, volume FROM market_history WHERE region_id=? AND type_id=? ORDER BY day`, p[0], p[1])
		if err != nil {
			return err
		}
		var hist []HistoryRow
		for hrows.Next() {
			var h HistoryRow
			if err := hrows.Scan(&h.Day, &h.Average, &h.Volume); err != nil {
				hrows.Close()
				return err
			}
			hist = append(hist, h)
		}
		hrows.Close()
		MarkOutliers(hist)
		tx, err := d.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, h := range hist {
			out := 0
			if h.Outlier {
				out = 1
			}
			if _, err := tx.ExecContext(ctx, d.rebind(`UPDATE market_history SET outlier=? WHERE region_id=? AND type_id=? AND day=?`), out, p[0], p[1], h.Day); err != nil {
				tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return d.SetKV(ctx, "outliers_v2", "1")
}

// ---------------------------------------------------------------------------
// Price alerts

// AlertMetrics are the snapshot fields an alert can watch.
var AlertMetrics = map[string]func(*Snapshot) *float64{
	"sell_p5":  func(s *Snapshot) *float64 { return s.SellP5 },
	"sell_min": func(s *Snapshot) *float64 { return s.SellMin },
	"buy_max":  func(s *Snapshot) *float64 { return s.BuyMax },
}

type Alert struct {
	ID          int64    `json:"id"`
	TypeID      int      `json:"type_id"`
	TypeName    string   `json:"type_name"`
	LocationID  int      `json:"location_id"` // region id or hub station id
	Metric      string   `json:"metric"`      // sell_p5 | sell_min | buy_max
	Op          string   `json:"op"`          // below | above
	Threshold   float64  `json:"threshold"`
	Note        string   `json:"note,omitempty"`
	CreatedAt   string   `json:"created_at"`
	Triggered   bool     `json:"triggered"`
	TriggeredAt string   `json:"triggered_at,omitempty"`
	LastValue   *float64 `json:"last_value,omitempty"`
	CheckedAt   string   `json:"checked_at,omitempty"`
}

func (d *Database) CreateAlert(ctx context.Context, a Alert) (int64, error) {
	var id int64
	err := d.queryRow(ctx, `INSERT INTO alerts (type_id, location_id, metric, op, threshold, note, created_at)
		VALUES (?,?,?,?,?,?,?) RETURNING id`, a.TypeID, a.LocationID, a.Metric, a.Op, a.Threshold, a.Note, nowStr()).Scan(&id)
	return id, err
}

func (d *Database) DeleteAlert(ctx context.Context, id int64) error {
	_, err := d.exec(ctx, `DELETE FROM alerts WHERE id=?`, id)
	return err
}

func (d *Database) ListAlerts(ctx context.Context) ([]Alert, error) {
	rows, err := d.query(ctx, `SELECT a.id, a.type_id, COALESCE(t.name,''), a.location_id, a.metric, a.op, a.threshold,
		COALESCE(a.note,''), a.created_at, a.triggered, COALESCE(a.triggered_at,''), a.last_value, COALESCE(a.checked_at,'')
		FROM alerts a LEFT JOIN types t ON t.type_id=a.type_id ORDER BY a.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		var trig int
		var last sql.NullFloat64
		if err := rows.Scan(&a.ID, &a.TypeID, &a.TypeName, &a.LocationID, &a.Metric, &a.Op, &a.Threshold, &a.Note,
			&a.CreatedAt, &trig, &a.TriggeredAt, &last, &a.CheckedAt); err != nil {
			return nil, err
		}
		a.Triggered, a.LastValue = trig != 0, nullF(last)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *Database) updateAlertState(ctx context.Context, a Alert) error {
	trig := 0
	if a.Triggered {
		trig = 1
	}
	var ta any
	if a.TriggeredAt != "" {
		ta = a.TriggeredAt
	}
	_, err := d.exec(ctx, `UPDATE alerts SET triggered=?, triggered_at=?, last_value=?, checked_at=? WHERE id=?`,
		trig, ta, a.LastValue, nowStr(), a.ID)
	return err
}

// EvaluateAlerts checks every alert against the latest snapshots and returns
// the alerts that newly fired (were not triggered before).
func (d *Database) EvaluateAlerts(ctx context.Context) ([]Alert, error) {
	alerts, err := d.ListAlerts(ctx)
	if err != nil {
		return nil, err
	}
	var fired []Alert
	for _, a := range alerts {
		snaps, err := d.CurrentSnapshotsForTypes(ctx, []int{a.TypeID}, []int{a.LocationID})
		if err != nil {
			return nil, err
		}
		a.LastValue = nil
		if len(snaps) > 0 {
			if get, ok := AlertMetrics[a.Metric]; ok {
				a.LastValue = get(&snaps[0])
			}
		}
		now := false
		if a.LastValue != nil {
			now = (a.Op == "below" && *a.LastValue <= a.Threshold) || (a.Op == "above" && *a.LastValue >= a.Threshold)
		}
		if now && !a.Triggered {
			a.TriggeredAt = nowStr()
			a.Triggered = true
			fired = append(fired, a)
		} else if !now {
			a.Triggered = false
		}
		if err := d.updateAlertState(ctx, a); err != nil {
			return nil, err
		}
	}
	return fired, nil
}

// ---------------------------------------------------------------------------
// Snapshot monthly rollup

type SnapshotMonth struct {
	RegionID   int      `json:"region_id"`
	TypeID     int      `json:"type_id"`
	Month      string   `json:"month"`
	SellP5     *float64 `json:"sell_p5"`
	BuyMax     *float64 `json:"buy_max"`
	SellVolume *float64 `json:"sell_volume"`
	Days       int      `json:"days"`
}

// SnapshotMonths returns every month present in the daily snapshots table.
func (d *Database) SnapshotMonths(ctx context.Context) ([]string, error) {
	rows, err := d.query(ctx, `SELECT DISTINCT substr(day,1,7) FROM market_snapshots ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var months []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		months = append(months, m)
	}
	return months, rows.Err()
}

// MissingRollupMonths returns months that have daily snapshot data but no
// snapshot_monthly row yet.
func (d *Database) MissingRollupMonths(ctx context.Context) ([]string, error) {
	rows, err := d.query(ctx, `SELECT DISTINCT substr(s.day,1,7) FROM market_snapshots s
		WHERE NOT EXISTS (SELECT 1 FROM snapshot_monthly m WHERE m.month = substr(s.day,1,7))
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var months []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		months = append(months, m)
	}
	return months, rows.Err()
}

// BackfillRollups reconciles missing monthly rollups for months that still
// have daily snapshot data. Returns rows written.
func (d *Database) BackfillRollups(ctx context.Context) (int64, error) {
	months, err := d.MissingRollupMonths(ctx)
	if err != nil || len(months) == 0 {
		return 0, err
	}
	return d.RollupSnapshots(ctx, months)
}

// RollupSnapshots recomputes snapshot_monthly for the given months from the
// daily snapshots (regions and hub stations alike). Returns rows written.
func (d *Database) RollupSnapshots(ctx context.Context, months []string) (int64, error) {
	if len(months) == 0 {
		return 0, nil
	}
	args := make([]any, len(months))
	for i, m := range months {
		args[i] = m
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Only replace months that still have daily data (pruned months keep their rollup).
	in := placeholders(len(months))
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM snapshot_monthly WHERE month IN (`+in+`)
		AND month IN (SELECT DISTINCT substr(day,1,7) FROM market_snapshots WHERE substr(day,1,7) IN (`+in+`))`), append(args, args...)...); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, d.rebind(`INSERT INTO snapshot_monthly (region_id, type_id, month, sell_p5, buy_max, sell_volume, days)
		SELECT region_id, type_id, substr(day,1,7), AVG(sell_p5), AVG(buy_max), AVG(sell_volume), COUNT(*)
		FROM market_snapshots WHERE substr(day,1,7) IN (`+in+`)
		GROUP BY region_id, type_id, substr(day,1,7)`), args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, tx.Commit()
}

// SnapshotMonthly returns rolled-up monthly order-book averages.
func (d *Database) SnapshotMonthly(ctx context.Context, typeIDs, regionIDs []int, months []string) ([]SnapshotMonth, error) {
	var where []string
	var args []any
	if len(typeIDs) > 0 {
		where = append(where, `type_id IN (`+placeholders(len(typeIDs))+`)`)
		args = append(args, intsToArgs(typeIDs)...)
	}
	if len(regionIDs) > 0 {
		where = append(where, `region_id IN (`+placeholders(len(regionIDs))+`)`)
		args = append(args, intsToArgs(regionIDs)...)
	}
	if len(months) > 0 {
		where = append(where, `month IN (`+placeholders(len(months))+`)`)
		for _, m := range months {
			args = append(args, m)
		}
	}
	q := `SELECT region_id, type_id, month, sell_p5, buy_max, sell_volume, days FROM snapshot_monthly`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := d.query(ctx, q+` ORDER BY month`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnapshotMonth
	for rows.Next() {
		var m SnapshotMonth
		var sp, bm, sv sql.NullFloat64
		if err := rows.Scan(&m.RegionID, &m.TypeID, &m.Month, &sp, &bm, &sv, &m.Days); err != nil {
			return nil, err
		}
		m.SellP5, m.BuyMax, m.SellVolume = nullF(sp), nullF(bm), nullF(sv)
		out = append(out, m)
	}
	return out, rows.Err()
}
