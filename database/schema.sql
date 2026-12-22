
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
    id           BIGSERIAL PRIMARY KEY,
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
    id       BIGSERIAL PRIMARY KEY,
    run_id   BIGINT,
    job      TEXT NOT NULL,
    at       TEXT NOT NULL,
    context  TEXT,
    message  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alerts (
    id             BIGSERIAL PRIMARY KEY,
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

CREATE TABLE IF NOT EXISTS contracts (
    contract_id        BIGINT PRIMARY KEY,
    region_id          INTEGER NOT NULL,
    type               TEXT NOT NULL,
    title              TEXT,
    issuer_id          BIGINT NOT NULL DEFAULT 0,
    issuer_corp_id     BIGINT NOT NULL DEFAULT 0,
    for_corporation    INTEGER NOT NULL DEFAULT 0,
    start_location_id  BIGINT NOT NULL DEFAULT 0,
    end_location_id    BIGINT NOT NULL DEFAULT 0,
    price              DOUBLE PRECISION NOT NULL DEFAULT 0,
    reward             DOUBLE PRECISION NOT NULL DEFAULT 0,
    collateral         DOUBLE PRECISION NOT NULL DEFAULT 0,
    buyout             DOUBLE PRECISION,
    volume             DOUBLE PRECISION NOT NULL DEFAULT 0,
    days_to_complete   INTEGER NOT NULL DEFAULT 0,
    date_issued        TEXT NOT NULL,
    date_expired       TEXT NOT NULL,
    first_seen         TEXT NOT NULL,
    last_seen          TEXT NOT NULL,
    active             INTEGER NOT NULL DEFAULT 1,
    gone_at            TEXT,
    items_status       TEXT NOT NULL DEFAULT 'pending',
    items_error        TEXT,
    jumps              INTEGER,
    alerted            INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_contracts_region ON contracts (region_id, active);
CREATE INDEX IF NOT EXISTS idx_contracts_active ON contracts (active, type);

CREATE TABLE IF NOT EXISTS contract_items (
    contract_id   BIGINT NOT NULL,
    record_id     BIGINT NOT NULL,
    type_id       INTEGER NOT NULL,
    quantity      BIGINT NOT NULL,
    is_included   INTEGER NOT NULL DEFAULT 1,
    is_singleton  INTEGER NOT NULL DEFAULT 0,
    is_bpc        INTEGER NOT NULL DEFAULT 0,
    me            INTEGER,
    te            INTEGER,
    runs          INTEGER,
    PRIMARY KEY (contract_id, record_id)
);
CREATE INDEX IF NOT EXISTS idx_contract_items_type ON contract_items (type_id);

-- Latest valuation of each contract against the Jita 4-4 order book and
-- The Forge trade history. Kept after a contract disappears so completed
-- single-item contracts can be counted as contract sales.
CREATE TABLE IF NOT EXISTS contract_values (
    contract_id     BIGINT PRIMARY KEY,
    valued_at       TEXT NOT NULL,
    value_sell      DOUBLE PRECISION NOT NULL DEFAULT 0,
    value_buy       DOUBLE PRECISION NOT NULL DEFAULT 0,
    value_wanted    DOUBLE PRECISION NOT NULL DEFAULT 0,
    unpriced_est    DOUBLE PRECISION NOT NULL DEFAULT 0,
    items_total     INTEGER NOT NULL DEFAULT 0,
    items_priced    INTEGER NOT NULL DEFAULT 0,
    distinct_types  INTEGER NOT NULL DEFAULT 0,
    singletons      INTEGER NOT NULL DEFAULT 0,
    bpcs            INTEGER NOT NULL DEFAULT 0,
    flagged         INTEGER NOT NULL DEFAULT 0,
    capped          INTEGER NOT NULL DEFAULT 0,
    researched      INTEGER NOT NULL DEFAULT 0,
    wanted_items    INTEGER NOT NULL DEFAULT 0,
    top_type_id     INTEGER NOT NULL DEFAULT 0,
    top_qty         BIGINT NOT NULL DEFAULT 0,
    top_share       DOUBLE PRECISION NOT NULL DEFAULT 0,
    single_type     INTEGER NOT NULL DEFAULT 0,
    ttl_days        DOUBLE PRECISION,
    ttl_weighted    DOUBLE PRECISION,
    volatility      DOUBLE PRECISION,
    liquid_7d       DOUBLE PRECISION NOT NULL DEFAULT 0,
    risk_isk        DOUBLE PRECISION NOT NULL DEFAULT 0,
    risk_cover      DOUBLE PRECISION NOT NULL DEFAULT 0,
    history_cover   DOUBLE PRECISION NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_contract_values_type ON contract_values (top_type_id);

-- Names of stations, structures and issuers seen on contracts.
CREATE TABLE IF NOT EXISTS eve_names (
    id         BIGINT PRIMARY KEY,
    name       TEXT NOT NULL,
    category   TEXT NOT NULL,
    system_id  INTEGER
);

-- Daily contract index per region (region_id 0 = all scanned regions).
CREATE TABLE IF NOT EXISTS contract_index_daily (
    day           TEXT NOT NULL,
    region_id     INTEGER NOT NULL,
    price_index   DOUBLE PRECISION,
    liquid_index  DOUBLE PRECISION,
    median_ttl    DOUBLE PRECISION,
    contracts     INTEGER NOT NULL DEFAULT 0,
    indexed       INTEGER NOT NULL DEFAULT 0,
    value_sell    DOUBLE PRECISION NOT NULL DEFAULT 0,
    profitable    INTEGER NOT NULL DEFAULT 0,
    profit_total  DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (day, region_id)
);

CREATE TABLE IF NOT EXISTS mer_series (
    dataset  TEXT NOT NULL,
    day      TEXT NOT NULL,
    k        TEXT NOT NULL,
    metric   TEXT NOT NULL,
    value    DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (dataset, day, k, metric)
);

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
    special_edition  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_sde_types_name ON sde_types (name);

CREATE TABLE IF NOT EXISTS sde_imports (
    id              BIGSERIAL PRIMARY KEY,
    build           TEXT NOT NULL,
    source          TEXT NOT NULL,
    checksum        TEXT NOT NULL,
    imported_at     TEXT NOT NULL,
    blueprint_count INTEGER NOT NULL DEFAULT 0,
    recipe_count    INTEGER NOT NULL DEFAULT 0,
    type_count      INTEGER NOT NULL DEFAULT 0,
    notes           TEXT
);

CREATE TABLE IF NOT EXISTS industry_recipe (
    recipe_id         BIGSERIAL PRIMARY KEY,
    blueprint_type_id INTEGER NOT NULL,
    activity          TEXT NOT NULL,
    output_type_id    INTEGER NOT NULL DEFAULT 0,
    output_quantity   INTEGER NOT NULL DEFAULT 1,
    probability       DOUBLE PRECISION NOT NULL DEFAULT 1,
    base_time_seconds INTEGER NOT NULL DEFAULT 0,
    max_runs          INTEGER NOT NULL DEFAULT 0,
    sde_version       TEXT NOT NULL,
    UNIQUE (blueprint_type_id, activity, output_type_id)
);
CREATE INDEX IF NOT EXISTS idx_industry_recipe_output ON industry_recipe (output_type_id, activity);
CREATE INDEX IF NOT EXISTS idx_industry_recipe_blueprint ON industry_recipe (blueprint_type_id, activity);

CREATE TABLE IF NOT EXISTS industry_recipe_input (
    recipe_id        INTEGER NOT NULL,
    material_type_id INTEGER NOT NULL,
    base_quantity    DOUBLE PRECISION NOT NULL,
    is_optional      INTEGER NOT NULL DEFAULT 0,
    consumption_class TEXT NOT NULL DEFAULT 'material',
    PRIMARY KEY (recipe_id, material_type_id, consumption_class)
);
CREATE INDEX IF NOT EXISTS idx_industry_input_material ON industry_recipe_input (material_type_id);

CREATE TABLE IF NOT EXISTS industry_recipe_skill (
    recipe_id     INTEGER NOT NULL,
    skill_type_id INTEGER NOT NULL,
    level         INTEGER NOT NULL,
    PRIMARY KEY (recipe_id, skill_type_id)
);

CREATE TABLE IF NOT EXISTS industry_system_index (
    system_id  INTEGER NOT NULL,
    activity   TEXT NOT NULL,
    cost_index DOUBLE PRECISION NOT NULL,
    fetched_at TEXT NOT NULL,
    PRIMARY KEY (system_id, activity)
);

CREATE TABLE IF NOT EXISTS industry_opportunities (
    region_id         INTEGER NOT NULL,
    profile_id        TEXT NOT NULL,
    type_id           INTEGER NOT NULL,
    blueprint_type_id INTEGER NOT NULL,
    activity          TEXT NOT NULL DEFAULT 'manufacturing',
    type_name         TEXT NOT NULL DEFAULT '',
    unit_cost         DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_cost        DOUBLE PRECISION NOT NULL DEFAULT 0,
    sell_p5           DOUBLE PRECISION NOT NULL DEFAULT 0,
    buy_max           DOUBLE PRECISION NOT NULL DEFAULT 0,
    net_sell          DOUBLE PRECISION NOT NULL DEFAULT 0,
    margin_pct        DOUBLE PRECISION NOT NULL DEFAULT 0,
    roi_pct           DOUBLE PRECISION NOT NULL DEFAULT 0,
    profit_per_job    DOUBLE PRECISION NOT NULL DEFAULT 0,
    capital           DOUBLE PRECISION NOT NULL DEFAULT 0,
    isk_per_hour      DOUBLE PRECISION NOT NULL DEFAULT 0,
    confidence        DOUBLE PRECISION NOT NULL DEFAULT 0,
    priced_inputs     INTEGER NOT NULL DEFAULT 0,
    total_inputs      INTEGER NOT NULL DEFAULT 0,
    computed_at       TEXT NOT NULL,
    PRIMARY KEY (region_id, profile_id, type_id, blueprint_type_id)
);
CREATE INDEX IF NOT EXISTS idx_industry_opp_rank ON industry_opportunities (region_id, profile_id, margin_pct DESC);
CREATE INDEX IF NOT EXISTS idx_industry_opp_roi ON industry_opportunities (region_id, profile_id, roi_pct DESC);
