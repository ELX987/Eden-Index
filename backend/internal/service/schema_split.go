package service

import "strings"

// Database domains for the split database layout.
const (
	DomainAll       = "all"
	DomainMarket    = "market"
	DomainContracts = "contracts"
	DomainIndustry  = "industry"
	DomainCombat    = "combat"
)

// ReferenceTableNames lists the shared reference tables present in every
// domain database. They are kept in sync by write-through from any domain.
var ReferenceTableNames = []string{"regions", "types", "solar_systems", "eve_names", "sde_types", "kv"}

// refSchemaSQL contains the DDL for the shared reference tables copied from the
// monolithic schema. Every domain database runs it first so the reference
// tables have identical definitions everywhere.
const refSchemaSQL = `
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

-- Static solar-system geometry and security, from the MER's static CSVs.
CREATE TABLE IF NOT EXISTS solar_systems (
    system_id       INTEGER PRIMARY KEY,
    name            TEXT NOT NULL,
    region_id       INTEGER NOT NULL DEFAULT 0,
    security        REAL NOT NULL DEFAULT 0,
    security_band   TEXT NOT NULL DEFAULT '',
    constellation   TEXT NOT NULL DEFAULT '',
    x               REAL NOT NULL DEFAULT 0,
    y               REAL NOT NULL DEFAULT 0,
    z               REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_solar_systems_region ON solar_systems (region_id);

-- Names of stations, structures and issuers seen on contracts.
CREATE TABLE IF NOT EXISTS eve_names (
    id         BIGINT PRIMARY KEY,
    name       TEXT NOT NULL,
    category   TEXT NOT NULL,
    system_id  INTEGER
);

CREATE TABLE IF NOT EXISTS sde_types (
    type_id          INTEGER PRIMARY KEY,
    name             TEXT NOT NULL,
    group_id         INTEGER NOT NULL DEFAULT 0,
    group_name       TEXT NOT NULL DEFAULT '',
    category_id      INTEGER NOT NULL DEFAULT 0,
    category_name    TEXT NOT NULL DEFAULT '',
    volume           DOUBLE PRECISION NOT NULL DEFAULT 0,
    packaged_volume  DOUBLE PRECISION NOT NULL DEFAULT 0,
    portion_size     INTEGER NOT NULL DEFAULT 1,
    published        INTEGER NOT NULL DEFAULT 0,
    base_price       DOUBLE PRECISION NOT NULL DEFAULT 0,
    tech_level       INTEGER NOT NULL DEFAULT 0,
    meta_group_id    INTEGER NOT NULL DEFAULT 0,
    meta_level       INTEGER NOT NULL DEFAULT 0,
    market_group_id  INTEGER NOT NULL DEFAULT 0,
    special_edition  INTEGER NOT NULL DEFAULT 0,
    time_bonus_per_level DOUBLE PRECISION NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_sde_types_name ON sde_types (name);

CREATE TABLE IF NOT EXISTS kv (
    k  TEXT PRIMARY KEY,
    v  TEXT NOT NULL
);
`

func schemaAutoID(driver string) string {
	if driver == "postgres" {
		return "BIGSERIAL PRIMARY KEY"
	}
	return "INTEGER PRIMARY KEY AUTOINCREMENT"
}

// SchemaSQLFor renders the schema for one database domain. DomainAll returns
// the complete monolithic schema; split domains include the shared reference
// schema plus the tables owned by that domain.
func SchemaSQLFor(domain, driver string) string {
	if domain == "" || domain == DomainAll {
		return SchemaSQL(driver)
	}
	var ddl string
	switch domain {
	case DomainMarket:
		ddl = refSchemaSQL + schemaTemplate + economicsSchema +
			crossmarketSchemaSQL + vulnerabilitySchemaSQL + predictionSchemaSQL + zkillSchemaSQL
	case DomainContracts:
		ddl = refSchemaSQL + contractSchema
	case DomainIndustry:
		ddl = refSchemaSQL + industrySchemaSQL
	case DomainCombat:
		ddl = refSchemaSQL + combatSchemaSQL
	default:
		return SchemaSQL(driver)
	}
	return strings.ReplaceAll(ddl, "{{AUTOID}}", schemaAutoID(driver))
}

var domainTables = map[string][]string{
	DomainMarket: {
		"market_groups", "market_snapshots", "market_history", "history_status",
		"tracked_types", "job_runs", "ingest_errors", "alerts", "snapshot_monthly",
		"mer_series", "market_cross_comparison", "system_threat_metrics",
		"system_stats", "type_predictions", "system_zkill",
	},
	DomainContracts: {
		"contracts", "contract_items", "contract_values", "contract_index_daily",
	},
	DomainIndustry: {
		"sde_imports", "industry_recipe", "industry_recipe_input",
		"industry_recipe_skill", "industry_system_index", "industry_opportunities",
	},
	DomainCombat: {
		"battle_impact", "battle_killmails", "battle_participants", "battle_valuations",
		"battles", "combat_baselines", "combat_import_jobs", "combat_raw_payloads",
		"combat_region_daily", "insurance_prices", "killmail_items",
	},
}

// TablesForDomain returns the non-reference tables owned by the given domain.
func TablesForDomain(domain string) []string {
	if domain == DomainAll {
		var out []string
		for _, d := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
			out = append(out, domainTables[d]...)
		}
		return out
	}
	tables := domainTables[domain]
	if len(tables) == 0 {
		return nil
	}
	out := make([]string, len(tables))
	copy(out, tables)
	return out
}

func validDomain(domain string) bool {
	switch domain {
	case "", DomainAll, DomainMarket, DomainContracts, DomainIndustry, DomainCombat:
		return true
	}
	return false
}
