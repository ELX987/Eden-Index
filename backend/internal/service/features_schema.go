package service

// featuresSchema holds the tables added by the Eden Index analysis features:
// cross-market gaps, system vulnerability scores and price predictions.
// SchemaSQL appends the three constants below; every statement is idempotent
// (IF NOT EXISTS) so they upgrade an existing database on startup.

const crossmarketSchemaSQL = `
-- Largest price gaps between a region and a trade hub, for one snapshot day.
-- A gap is a candidate buy-low/sell-high route: buy in the hub, sell in the
-- region (or the reverse, depending on which side is cheaper).
CREATE TABLE IF NOT EXISTS market_cross_comparison (
    type_id         INTEGER NOT NULL,
    region_id       INTEGER NOT NULL,
    hub_id          INTEGER NOT NULL,
    snapshot_day    TEXT NOT NULL,
    region_price    DOUBLE PRECISION NOT NULL,
    hub_price       DOUBLE PRECISION NOT NULL,
    gap_pct         DOUBLE PRECISION NOT NULL,
    region_volume   BIGINT NOT NULL DEFAULT 0,
    hub_volume      BIGINT NOT NULL DEFAULT 0,
    region_orders   INTEGER NOT NULL DEFAULT 0,
    hub_orders      INTEGER NOT NULL DEFAULT 0,
    confidence      DOUBLE PRECISION NOT NULL DEFAULT 0,
    profit_unit     DOUBLE PRECISION NOT NULL DEFAULT 0,
    computed_at     TEXT NOT NULL,
    PRIMARY KEY (type_id, region_id, hub_id, snapshot_day)
);
CREATE INDEX IF NOT EXISTS idx_cross_region ON market_cross_comparison (region_id, hub_id, snapshot_day, confidence DESC);
CREATE INDEX IF NOT EXISTS idx_cross_type ON market_cross_comparison (type_id, snapshot_day DESC);
`

const vulnerabilitySchemaSQL = `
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

-- Raw inputs behind a vulnerability score, recomputed each night.
CREATE TABLE IF NOT EXISTS system_threat_metrics (
    system_id         INTEGER PRIMARY KEY,
    region_id         INTEGER NOT NULL,
    computed_at       TEXT NOT NULL,
    window_days       INTEGER NOT NULL DEFAULT 30,
    kills_30d         REAL NOT NULL DEFAULT 0,
    isk_lost_30d      REAL NOT NULL DEFAULT 0,
    battle_days_30d   INTEGER NOT NULL DEFAULT 0,
    contracts_30d     INTEGER NOT NULL DEFAULT 0,
    contract_value_30d DOUBLE PRECISION NOT NULL DEFAULT 0,
    trade_30d         REAL NOT NULL DEFAULT 0,
    produced_30d      REAL NOT NULL DEFAULT 0,
    destroyed_30d     REAL NOT NULL DEFAULT 0,
    bounties_30d      REAL NOT NULL DEFAULT 0,
    security          REAL NOT NULL DEFAULT 0,
    confidence        REAL NOT NULL DEFAULT 0,
    source_count      INTEGER NOT NULL DEFAULT 0
);

-- The score itself, with the three weighted components.
CREATE TABLE IF NOT EXISTS system_stats (
    system_id     INTEGER PRIMARY KEY,
    region_id     INTEGER NOT NULL,
    score         REAL NOT NULL,
    military      REAL NOT NULL,
    economic      REAL NOT NULL,
    political     REAL NOT NULL,
    security_risk REAL NOT NULL DEFAULT 0,
    tier          TEXT NOT NULL,
    confidence    REAL NOT NULL DEFAULT 0,
    computed_at   TEXT NOT NULL,
    window_days   INTEGER NOT NULL DEFAULT 30
);
CREATE INDEX IF NOT EXISTS idx_system_stats_score ON system_stats (score DESC, computed_at DESC);
CREATE INDEX IF NOT EXISTS idx_system_stats_region ON system_stats (region_id, score DESC);
`

const predictionSchemaSQL = `
-- Latest 30-day price prediction per type and region. One row is kept: the
-- prediction is a model, not an archive.
CREATE TABLE IF NOT EXISTS type_predictions (
    type_id           INTEGER NOT NULL,
    region_id         INTEGER NOT NULL,
    as_of             TEXT NOT NULL,
    method            TEXT NOT NULL,
    predicted_sell_p5 DOUBLE PRECISION NOT NULL,
    predicted_buy_max DOUBLE PRECISION NOT NULL,
    predicted_avg     DOUBLE PRECISION NOT NULL,
    predicted_volume  DOUBLE PRECISION NOT NULL,
    low_80            DOUBLE PRECISION NOT NULL,
    high_80           DOUBLE PRECISION NOT NULL,
    low_95            DOUBLE PRECISION NOT NULL,
    high_95           DOUBLE PRECISION NOT NULL,
    confidence        DOUBLE PRECISION NOT NULL,
    history_days      INTEGER NOT NULL,
    best_buy_region_id   INTEGER NOT NULL DEFAULT 0,
    best_buy_region_name TEXT NOT NULL DEFAULT '',
    best_buy_price       DOUBLE PRECISION NOT NULL DEFAULT 0,
    best_sell_region_id  INTEGER NOT NULL DEFAULT 0,
    best_sell_region_name TEXT NOT NULL DEFAULT '',
    best_sell_price      DOUBLE PRECISION NOT NULL DEFAULT 0,
    cross_region_gap_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
    predicted_gap_pct    DOUBLE PRECISION NOT NULL DEFAULT 0,
    computed_at       TEXT NOT NULL,
    PRIMARY KEY (type_id, region_id)
);
CREATE INDEX IF NOT EXISTS idx_predictions_asof ON type_predictions (computed_at DESC);
CREATE INDEX IF NOT EXISTS idx_predictions_region ON type_predictions (region_id, confidence DESC);
`

// zkillSchemaSQL stores the external Zkillboard activity snapshot used by the
// system threat page alongside the MER/ESI inputs.
const zkillSchemaSQL = `
CREATE TABLE IF NOT EXISTS system_zkill (
    system_id                 INTEGER PRIMARY KEY,
    computed_at               TEXT NOT NULL,
    kills_30d                 REAL NOT NULL DEFAULT 0,
    isk_destroyed_30d         REAL NOT NULL DEFAULT 0,
    isk_lost_30d              REAL NOT NULL DEFAULT 0,
    capital_engagements_30d   INTEGER NOT NULL DEFAULT 0,
    super_engagements_30d     INTEGER NOT NULL DEFAULT 0,
    blackops_engagements_30d  INTEGER NOT NULL DEFAULT 0,
    mining_ships_30d          INTEGER NOT NULL DEFAULT 0,
    ratting_ships_30d         INTEGER NOT NULL DEFAULT 0,
    active_pilots_30d         REAL NOT NULL DEFAULT 0,
    activity_score            REAL NOT NULL DEFAULT 0,
    top_groups                TEXT NOT NULL DEFAULT '',
    source                    TEXT NOT NULL DEFAULT 'zkillboard'
);
CREATE INDEX IF NOT EXISTS idx_system_zkill_activity ON system_zkill (activity_score DESC);
`

func featureSchemaSQL() string {
	return crossmarketSchemaSQL + vulnerabilitySchemaSQL + predictionSchemaSQL + zkillSchemaSQL
}
