package service

// industrySchemaSQL defines the static-data recipe graph and derived tables for
// the Industry Intelligence feature. Every statement is idempotent so it
// upgrades existing databases in place.
const industrySchemaSQL = `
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

CREATE TABLE IF NOT EXISTS sde_imports (
    id              {{AUTOID}},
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
    recipe_id         {{AUTOID}},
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
    sell_volume       BIGINT NOT NULL DEFAULT 0,
    buy_volume        BIGINT NOT NULL DEFAULT 0,
    liquidity_score   DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (region_id, profile_id, type_id, blueprint_type_id)
);
CREATE INDEX IF NOT EXISTS idx_industry_opp_rank ON industry_opportunities (region_id, profile_id, margin_pct DESC);
CREATE INDEX IF NOT EXISTS idx_industry_opp_roi ON industry_opportunities (region_id, profile_id, roi_pct DESC);
`
