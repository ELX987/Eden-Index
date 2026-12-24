package service

// combatSchemaSQL defines the Combat and Battle Intelligence tables: imported
// battles, canonical killmails, exploded items, participants, versioned
// valuations, regional impact, daily combat rollups, baselines, import jobs,
// raw provider payloads and ESI insurance prices. Every statement is
// idempotent so existing databases upgrade in place.
const combatSchemaSQL = `
CREATE TABLE IF NOT EXISTS battles (
    id                      {{AUTOID}},
    source                  TEXT NOT NULL,
    source_id               TEXT NOT NULL DEFAULT '',
    source_url              TEXT NOT NULL DEFAULT '',
    title                   TEXT NOT NULL DEFAULT '',
    started_at              TEXT NOT NULL,
    ended_at                TEXT NOT NULL,
    region_id               INTEGER NOT NULL DEFAULT 0,
    region_name             TEXT NOT NULL DEFAULT '',
    system_id               INTEGER NOT NULL DEFAULT 0,
    system_name             TEXT NOT NULL DEFAULT '',
    constellation           TEXT NOT NULL DEFAULT '',
    security                REAL NOT NULL DEFAULT 0,
    security_band           TEXT NOT NULL DEFAULT '',
    scope                   TEXT NOT NULL DEFAULT 'system',
    grouping_method         TEXT NOT NULL DEFAULT '',
    grouping_confidence     DOUBLE PRECISION NOT NULL DEFAULT 0,
    is_skirmish             INTEGER NOT NULL DEFAULT 0,
    killmail_count          INTEGER NOT NULL DEFAULT 0,
    destroyed_isk           DOUBLE PRECISION NOT NULL DEFAULT 0,
    dropped_isk             DOUBLE PRECISION NOT NULL DEFAULT 0,
    gross_loss_isk          DOUBLE PRECISION NOT NULL DEFAULT 0,
    insurance_est_isk       DOUBLE PRECISION NOT NULL DEFAULT 0,
    net_loss_isk            DOUBLE PRECISION NOT NULL DEFAULT 0,
    replacement_demand_isk  DOUBLE PRECISION NOT NULL DEFAULT 0,
    methodology_version     TEXT NOT NULL DEFAULT 'combat-v1',
    confidence              DOUBLE PRECISION NOT NULL DEFAULT 0,
    impact_score            DOUBLE PRECISION NOT NULL DEFAULT 0,
    valuation_as_of         TEXT NOT NULL DEFAULT '',
    provenance_json         TEXT NOT NULL DEFAULT '{}',
    imported_at             TEXT NOT NULL,
    updated_at              TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_battles_started ON battles (started_at DESC);
CREATE INDEX IF NOT EXISTS idx_battles_region ON battles (region_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_battles_system ON battles (system_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_battles_impact ON battles (impact_score DESC);
CREATE INDEX IF NOT EXISTS idx_battles_destroyed ON battles (destroyed_isk DESC);

CREATE TABLE IF NOT EXISTS battle_killmails (
    killmail_id             INTEGER PRIMARY KEY,
    battle_id               INTEGER NOT NULL,
    killmail_hash           TEXT NOT NULL DEFAULT '',
    occurred_at             TEXT NOT NULL,
    system_id               INTEGER NOT NULL DEFAULT 0,
    region_id               INTEGER NOT NULL DEFAULT 0,
    victim_character_id     INTEGER NOT NULL DEFAULT 0,
    victim_character_name   TEXT NOT NULL DEFAULT '',
    victim_corporation_id   INTEGER NOT NULL DEFAULT 0,
    victim_corporation_name TEXT NOT NULL DEFAULT '',
    victim_alliance_id      INTEGER NOT NULL DEFAULT 0,
    victim_alliance_name    TEXT NOT NULL DEFAULT '',
    victim_ship_type_id     INTEGER NOT NULL DEFAULT 0,
    victim_ship_name        TEXT NOT NULL DEFAULT '',
    victim_ship_class       TEXT NOT NULL DEFAULT 'other',
    attacker_count          INTEGER NOT NULL DEFAULT 0,
    attackers_json          TEXT NOT NULL DEFAULT '[]',
    destroyed_isk           DOUBLE PRECISION NOT NULL DEFAULT 0,
    dropped_isk             DOUBLE PRECISION NOT NULL DEFAULT 0,
    gross_loss_isk          DOUBLE PRECISION NOT NULL DEFAULT 0,
    insurance_est_isk       DOUBLE PRECISION NOT NULL DEFAULT 0,
    net_loss_isk            DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_value_isk         DOUBLE PRECISION NOT NULL DEFAULT 0,
    valuation_as_of         TEXT NOT NULL DEFAULT '',
    valuation_lag_days      INTEGER NOT NULL DEFAULT 0,
    price_coverage          DOUBLE PRECISION NOT NULL DEFAULT 0,
    confidence              DOUBLE PRECISION NOT NULL DEFAULT 0,
    source                  TEXT NOT NULL DEFAULT '',
    raw_key                 TEXT NOT NULL DEFAULT '',
    created_at              TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_battle_killmails_battle ON battle_killmails (battle_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_battle_killmails_region ON battle_killmails (region_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_battle_killmails_system ON battle_killmails (system_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_battle_killmails_ship ON battle_killmails (victim_ship_type_id);

CREATE TABLE IF NOT EXISTS killmail_items (
    killmail_id        INTEGER NOT NULL,
    item_index         INTEGER NOT NULL,
    item_type_id       INTEGER NOT NULL,
    item_name          TEXT NOT NULL DEFAULT '',
    quantity_destroyed INTEGER NOT NULL DEFAULT 0,
    quantity_dropped   INTEGER NOT NULL DEFAULT 0,
    flag               INTEGER NOT NULL DEFAULT 0,
    singleton          INTEGER NOT NULL DEFAULT 0,
    is_bpc             INTEGER NOT NULL DEFAULT 0,
    is_hull            INTEGER NOT NULL DEFAULT 0,
    unit_value         DOUBLE PRECISION NOT NULL DEFAULT 0,
    value_basis        TEXT NOT NULL DEFAULT '',
    confidence         DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (killmail_id, item_index)
);
CREATE INDEX IF NOT EXISTS idx_killmail_items_type ON killmail_items (item_type_id);

CREATE TABLE IF NOT EXISTS battle_participants (
    battle_id      INTEGER NOT NULL,
    entity_type    TEXT NOT NULL,
    entity_id      INTEGER NOT NULL,
    entity_name    TEXT NOT NULL DEFAULT '',
    role           TEXT NOT NULL,
    kills          INTEGER NOT NULL DEFAULT 0,
    losses         INTEGER NOT NULL DEFAULT 0,
    isk_destroyed  DOUBLE PRECISION NOT NULL DEFAULT 0,
    isk_lost       DOUBLE PRECISION NOT NULL DEFAULT 0,
    ships_json     TEXT NOT NULL DEFAULT '[]',
    first_seen     TEXT NOT NULL DEFAULT '',
    last_seen      TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (battle_id, entity_type, entity_id, role)
);
CREATE INDEX IF NOT EXISTS idx_battle_participants_entity ON battle_participants (entity_type, entity_id);

CREATE TABLE IF NOT EXISTS battle_valuations (
    id                       {{AUTOID}},
    battle_id                INTEGER NOT NULL,
    as_of                    TEXT NOT NULL,
    methodology_version      TEXT NOT NULL DEFAULT 'combat-v1',
    destroyed_isk            DOUBLE PRECISION NOT NULL DEFAULT 0,
    dropped_isk              DOUBLE PRECISION NOT NULL DEFAULT 0,
    gross_loss_isk           DOUBLE PRECISION NOT NULL DEFAULT 0,
    insurance_basic_isk      DOUBLE PRECISION NOT NULL DEFAULT 0,
    insurance_expected_isk   DOUBLE PRECISION NOT NULL DEFAULT 0,
    insurance_max_isk        DOUBLE PRECISION NOT NULL DEFAULT 0,
    net_loss_isk             DOUBLE PRECISION NOT NULL DEFAULT 0,
    replacement_demand_isk   DOUBLE PRECISION NOT NULL DEFAULT 0,
    market_basis             TEXT NOT NULL DEFAULT '',
    coverage                 DOUBLE PRECISION NOT NULL DEFAULT 0,
    confidence               DOUBLE PRECISION NOT NULL DEFAULT 0,
    lag_days                 INTEGER NOT NULL DEFAULT 0,
    breakdown_json           TEXT NOT NULL DEFAULT '{}',
    created_at               TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_battle_valuations_battle ON battle_valuations (battle_id, created_at DESC);

CREATE TABLE IF NOT EXISTS battle_impact (
    battle_id           INTEGER PRIMARY KEY,
    region_id           INTEGER NOT NULL DEFAULT 0,
    impact_score        DOUBLE PRECISION NOT NULL DEFAULT 0,
    scale_score         DOUBLE PRECISION NOT NULL DEFAULT 0,
    rarity_pct          DOUBLE PRECISION NOT NULL DEFAULT 0,
    absorption_score    DOUBLE PRECISION NOT NULL DEFAULT 0,
    production_score    DOUBLE PRECISION NOT NULL DEFAULT 0,
    strategic_share     DOUBLE PRECISION NOT NULL DEFAULT 0,
    tempo_score         DOUBLE PRECISION NOT NULL DEFAULT 0,
    trade_absorption_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
    production_pct      DOUBLE PRECISION NOT NULL DEFAULT 0,
    baseline_window     INTEGER NOT NULL DEFAULT 90,
    baseline_sample     INTEGER NOT NULL DEFAULT 0,
    baseline_source     TEXT NOT NULL DEFAULT '',
    components_json     TEXT NOT NULL DEFAULT '{}',
    confidence          DOUBLE PRECISION NOT NULL DEFAULT 0,
    computed_at         TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS combat_region_daily (
    region_id               INTEGER NOT NULL,
    day                     TEXT NOT NULL,
    kills                   INTEGER NOT NULL DEFAULT 0,
    isk_destroyed           DOUBLE PRECISION NOT NULL DEFAULT 0,
    isk_dropped             DOUBLE PRECISION NOT NULL DEFAULT 0,
    battles                 INTEGER NOT NULL DEFAULT 0,
    unique_pilots           INTEGER NOT NULL DEFAULT 0,
    capital_losses          INTEGER NOT NULL DEFAULT 0,
    structure_losses        INTEGER NOT NULL DEFAULT 0,
    imported_kills          INTEGER NOT NULL DEFAULT 0,
    imported_isk_destroyed  DOUBLE PRECISION NOT NULL DEFAULT 0,
    imported_battles        INTEGER NOT NULL DEFAULT 0,
    mer_kills               REAL NOT NULL DEFAULT 0,
    mer_isk_destroyed       REAL NOT NULL DEFAULT 0,
    source_coverage         TEXT NOT NULL DEFAULT '',
    updated_at              TEXT NOT NULL,
    PRIMARY KEY (region_id, day)
);
CREATE INDEX IF NOT EXISTS idx_combat_region_daily_day ON combat_region_daily (day DESC);

CREATE TABLE IF NOT EXISTS combat_baselines (
    region_id    INTEGER NOT NULL,
    window_days  INTEGER NOT NULL,
    sample_n     INTEGER NOT NULL DEFAULT 0,
    p50          DOUBLE PRECISION NOT NULL DEFAULT 0,
    p75          DOUBLE PRECISION NOT NULL DEFAULT 0,
    p90          DOUBLE PRECISION NOT NULL DEFAULT 0,
    p95          DOUBLE PRECISION NOT NULL DEFAULT 0,
    p99          DOUBLE PRECISION NOT NULL DEFAULT 0,
    max_value    DOUBLE PRECISION NOT NULL DEFAULT 0,
    mean_value   DOUBLE PRECISION NOT NULL DEFAULT 0,
    source_mix   TEXT NOT NULL DEFAULT '',
    computed_at  TEXT NOT NULL,
    PRIMARY KEY (region_id, window_days)
);

CREATE TABLE IF NOT EXISTS combat_import_jobs (
    job_id           TEXT PRIMARY KEY,
    source           TEXT NOT NULL DEFAULT '',
    reference        TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL,
    progress         TEXT NOT NULL DEFAULT '',
    warnings_json    TEXT NOT NULL DEFAULT '[]',
    result_battle_id INTEGER NOT NULL DEFAULT 0,
    error            TEXT NOT NULL DEFAULT '',
    killmail_count   INTEGER NOT NULL DEFAULT 0,
    request_json     TEXT NOT NULL DEFAULT '{}',
    requester_hash   TEXT NOT NULL DEFAULT '',
    requested_at     TEXT NOT NULL,
    started_at       TEXT NOT NULL DEFAULT '',
    finished_at      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_combat_import_jobs_status ON combat_import_jobs (status, requested_at);

CREATE TABLE IF NOT EXISTS combat_raw_payloads (
    id          {{AUTOID}},
    source      TEXT NOT NULL,
    ref         TEXT NOT NULL DEFAULT '',
    sha256      TEXT NOT NULL DEFAULT '',
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    body_b64    TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS insurance_prices (
    type_id    INTEGER NOT NULL,
    level      TEXT NOT NULL,
    cost       DOUBLE PRECISION NOT NULL DEFAULT 0,
    payout     DOUBLE PRECISION NOT NULL DEFAULT 0,
    fetched_at TEXT NOT NULL,
    PRIMARY KEY (type_id, level)
);
`
