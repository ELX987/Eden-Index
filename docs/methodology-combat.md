# Combat & Battle Intelligence methodology

Combat & Battle Intelligence turns public killmails into canonical, deduplicated
battles, values them against Eden Index's own regional order-book data, and
places each fight in its regional economic context. It is descriptive analysis
of public data, not a military recommendation or an official leaderboard.

## Database layout

Combat tables (`battles`, `battle_killmails`, `killmail_items`,
`battle_participants`, `battle_valuations`, `battle_impact`,
`combat_region_daily`, `combat_baselines`, `combat_import_jobs`,
`combat_raw_payloads`, `insurance_prices`) live in the **combat** database
(`EDEN_COMBAT_DSN`, default sibling `eden-index-combat.db`). Combat services
write there, and read market snapshots, monthly averages, MER series,
`market_history`, `sde_types`, `eve_names` and other shared reference data from
the **market** database (`EDEN_DB_DSN`) through separate database handles.
There are no cross-database SQL joins; shared reference tables (`regions`,
`types`, `solar_systems`, `eve_names`, `sde_types`, plus a small per-database
`kv`) are replicated in each domain database and kept in sync on write. This
keeps SQLite readers and writers isolated per domain, so a long market snapshot
query or write does not block combat imports or contract scans. See
[README Database architecture](../README.md#database-architecture) and
[OPERATIONS.md](OPERATIONS.md).

## Sources and provenance

| Source | Used for | Notes |
|---|---|---|
| EVE ESI `/killmails/{id}/{hash}/` | Canonical killmail payloads (victim, attackers, items, system, time). | Requires both the killmail id and the hash from a provider; Eden Index never guesses hashes. |
| EVE ESI `/insurance/prices/` | Per-hull basic/standard/bronze/silver/gold/platinum insurance cost and payout. | Refreshed by the `combat` job and cached in `insurance_prices`. |
| EVE ESI `/universe/names/` | Pilot, corporation, alliance, system and type names. | Resolved during import when the importer is available; stored in `eve_names` and on participant/killmail rows. |
| Zkillboard public API | Reference resolution (kill URL → hash, related system/time window → killmail ids/hashes). | Same polite rate limit as the System Threat enrichment (`EDEN_ZKILL_RPS`, default 1 rps). |
| Zkillboard R2Z2 daily archive (`r2z2.zkillboard.com`) | Automatic daily full killmail import (`combat-archive`): daily counts, compact id→hash index and raw ESI-shape killmails. | Public archive endpoints documented at <https://zkillboard.com/api/docs/#archives>; see [Daily zKillboard archive ingestion](#daily-zkillboard-archive-ingestion). |
| Manual import | ESI-format killmail JSON payloads, `killmail_id,hash` CSV rows, or `id:hash` references. | Bounded request size and killmail count; no arbitrary URLs are fetched. |
| MER (`battles`, `kills_region`, `region_figures`) | Historical battle baselines, regional kill totals, trade and production context. | Stored in `mer_series` by the MER importer (market database). |
| Eden Index market data | Item and hull valuation, trade depth, liquidity. | `market_snapshots`, `snapshot_monthly`, `types` (CCP average/adjusted prices) and `sde_types`. |

Ads and third-party killboard pages are not scraped. External requests are made
only to the configured ESI base, Zkillboard base and the configured R2Z2 archive
base, using documented public routes, with the retry, backoff and rate-limit
handling described in this document. Raw provider responses kept for audit
(`combat_raw_payloads`) are gzip-compressed and pruned after their retention
window.

## Import pipeline

An import is accepted at `POST /api/v1/battles/import` and processed
asynchronously so HTTP requests never block on ESI or Zkillboard. The job moves
through `queued → validating → fetching → parsing → deduplicating → valuing →
completed` (or `failed`), and `GET /api/v1/battles/import/{job_id}` reports
progress and warnings.

1. **Validate** input type, counts, identifiers, URL allowlist and byte limits.
2. **Fetch** referenced killmails from ESI (or resolve zKillboard kill/related
   references with the Zkillboard client). Manual payloads skip fetching.
3. **Parse** into a canonical killmail input: id, hash, time, system, region,
   victim identities, attackers, and items with destroyed/dropped quantities and
   flags. Items that merely repeat the victim hull at flag 0 are dropped because
   the hull is valued and stored explicitly.
4. **Group** killmails into battles (below).
5. **Deduplicate and merge** against existing killmails so the same killmail is
   never counted twice.
6. **Value** each killmail and the battle as a whole, version the valuation, and
   compute the regional impact score.
7. **Update** participant aggregates, battle summary columns, impact and
   provenance.

## Battle construction and deduplication

- **Explicit membership** (a zKillboard related report or a manual report with
  `group`/`scope`): all referenced killmails form one battle with grouping
  confidence 100. The scope is recorded as `system`, `constellation`, `region`
  or whatever the source supplied.
- **Automatic grouping** (bare killmail references/payloads): killmails are
  bucketed by solar system and time, splitting when the inactivity gap exceeds
  15 minutes or the total span exceeds 4 hours. Within a time cluster a
  participant graph is built from characters (falling back to corporation, then
  alliance when a character id is absent) where every killmail connects all of
  its participants. Each connected component is a separate fight, so a third
  party unrelated to the main engagement does not inflate it. Grouping
  confidence for automatic fights is 70.
- **Skirmishes** are fights below the battle threshold (fewer than 2 killmails
  and less than 50 million ISK destroyed). They are kept and marked
  `is_skirmish = 1`; callers can exclude them with `skirmish=0`.
- **Deduplication** is global on `killmail_id`. A new import that contains a
  killmail already belonging to a battle is merged into the existing battle. If
  new killmails bridge two existing battles, they are merged into the older
  battle; the merge is recorded in the provenance `merge_audit`. Re-importing a
  battle is idempotent: no killmail or ISK is double counted.

Battle timestamps are the minimum and maximum killmail times. Region, system,
constellation, security and security band come from `solar_systems` via the
dominant killmail system, and region names from `regions`. Titles are
sanitized/truncated and default to a short generated summary
(`<system> — <count> ships, <ISK>`).

## Valuation

Valuation is deterministic and versioned (`combat-v1`). Each revaluation writes
a new `battle_valuations` row so historical figures remain auditable.

### Item and hull price cascade

For each item type at the battle date and region, the first available price in
this cascade is used (per line, with the basis recorded on `killmail_items`):

1. `regional_snapshot_p5` — nearest daily order-book snapshot in the battle
   region within ±45 days (`market_snapshots.sell_p5`, falling back to
   `sell_min`). Snapshot confidence 100.
2. `regional_monthly_p5` — nearest `snapshot_monthly` row at or before the
   battle month within 12 months. Confidence 85.
3. `forge_snapshot_p5` — same daily lookup in The Forge (region 10000002) as a
   liquid market fallback. Confidence 70.
4. `forge_monthly_p5` — The Forge monthly averages. Confidence 70.
5. `ccp_average` — CCP's global average price from `types`. Confidence 55.
6. `ccp_adjusted` — CCP's adjusted price from `types`. Confidence 45.
7. `base_price_estimate` — SDE base price (`sde_types.base_price`) as a
   last-resort estimate. Confidence 25.
8. `unpriced` — no price; value 0 and confidence 0.

The synthetic hull line uses the same cascade for the victim ship type with
quantity 1, destroyed. Other items use `quantity_destroyed` for destroyed value
and `quantity_dropped` for dropped value. All prices are per unit in ISK.

### Killmail valuation

- `destroyed_isk` = hull price + Σ destroyed item quantities × unit price.
- `dropped_isk` = Σ dropped item quantities × unit price.
- `gross_loss_isk` = `destroyed_isk + dropped_isk`.
- Insurance: for the victim hull, `insurance_basic_isk` is the basic payout and
  `insurance_max_isk` is the highest available payout (platinum). The expected
  payout is `0.5 × max payout` (an explicit assumption, reported in the
  breakdown), used as `insurance_est_isk`. When no insurance row exists the
  estimate is 0 and confidence is penalised.
- `net_loss_isk` = `gross_loss_isk − insurance_est_isk`, floored at 0.
- `replacement_demand_isk` = `destroyed_isk` (what it costs to replace hull and
  destroyed modules at market prices).
- `price_coverage` = priced line weight ÷ total line weight, where weight is
  line quantity (hull = 1). Unpriced lines count toward the denominator.
- `valuation_lag_days` = quantity-weighted lag of the chosen price sources from
  the battle date; `confidence` is a weighted average of per-line source
  confidence, lowered for unpriced lines and missing insurance. Monthly price
  rows are dated to the first day of their month for lag and recency purposes.

### Battle valuation

Battle aggregates sum distinct killmails in the battle. The `breakdown_json`
stored with each version records the ISK-weighted price-basis mix, item counts,
priced/unpriced items, coverage, lag, the insurance assumption, the largest
items, and warnings. `coverage`, `confidence` and `lag_days` are propagated to
the battle summary.

The `POST /api/v1/battles/{id}/revalue` endpoint (and the scheduled combat job
for recent battles) re-runs the cascade against current prices and insurance
data, appends a new valuation version, and recomputes impact.

## Regional impact model

Impact is a 0–100 descriptive score composed of six bounded components, each
stored with raw inputs in `battle_impact.components_json` so every number can
be explained:

| Component | Weight | Raw signal |
|---|---|---|
| Scale | 25% | `log10(1 + destroyed_isk) / log10(1 + 100e9)`, clamped to [0, 1]. |
| Rarity | 25% | Empirical percentile of the battle's `destroyed_isk` against the region's 90-day battle baseline (falls back to the global baseline; neutral 0.5 with reduced confidence if no baseline exists). |
| Trade absorption | 15% | `replacement_demand_isk / (regional daily trade ISK × 7 days)`, clamped to [0, 1]. Regional daily trade comes from the latest MER `region_figures.trade_value` divided by 30, falling back to the last 30 days of `market_history` (average × volume). The percentage is reported as `trade_absorption_pct`. |
| Production pressure | 10% | `replacement_demand_isk / latest MER region_figures.produced_value`, clamped to [0, 1]. Reported as `production_pct`. |
| Strategic share | 15% | Share of the battle's destroyed ISK in capital ships, supercapitals, structures and freighters (classified from SDE ship groups/categories). |
| Tempo | 10% | Ratio of battles in the region over the last 7 days versus the prior 7 days, mapped to [0, 1]. |

`impact_score = 100 × (0.25·scale + 0.25·rarity + 0.15·absorption + 0.10·production + 0.15·strategic + 0.10·tempo)`.

Impact **confidence** blends valuation confidence (50%), baseline sample size
(up to 10%), regional visibility (up to 25%: market regions with active orders
score highest; low-visibility/wormhole regions lower) and price coverage. The
components, weights, baseline source/sample/window, and warnings are returned
by the API and shown on the battle page.

### Baselines and rollups

- `combat_baselines` stores p50/p75/p90/p95/p99/max/mean of historical battle
  destruction per region (and region 0 for the global fallback) over 90- and
  180-day windows. Samples combine MER `battles` rows (top system-hour fights,
  with region names read from the composite MER key) and imported battle
  `destroyed_isk` values.
- `combat_region_daily` stores imported battle/killmail aggregates (kills, ISK
  destroyed/dropped, battles, unique pilots, capital/structure losses) alongside
  MER `kills_region` monthly totals placed on the first day of each month.
  Raw MER figures are always kept in `mer_kills` / `mer_isk_destroyed` and
  imported figures in `imported_*`. The top-level `kills` / `isk_destroyed`
  columns prefer imported data on a day that has imports (avoiding mixing a
  monthly MER total with a partial set of imported killmails) and fall back to
  MER totals otherwise. Each row records `source_coverage` (`imported`, `mer`
  or `imported+mer`) so partial coverage is visible rather than hidden.
- `unique_pilots` counts distinct non-zero victim character IDs for imported
  killmails (attackers are not included because ESI killmail lists can repeat
  them across hundreds of kills). Regional summary `capital_losses` counts
  capital and supercapital victim hulls; `structure_losses` counts structure
  victims.

## Daily zKillboard archive ingestion

The scheduled `combat-archive` job (worker job name for API/admin status) pulls
zKillboard's daily full killmail archive from R2Z2 as documented at
<https://zkillboard.com/api/docs/#archives>:

- `GET https://r2z2.zkillboard.com/history/totals.json` — daily killmail counts
  per UTC date (cached for one day per the provider docs).
- `GET https://r2z2.zkillboard.com/history/{YYYYMMDD}.json` — compact killmail
  id → hash index, used for hashes and provenance.
- `GET https://r2z2.zkillboard.com/history/raw/{YYYYMMDD}.json` — daily full
  raw killmail archive: a JSON object keyed by killmail id whose entries are in
  ESI killmail shape (victim, items, attackers). It is streamed into a cache
  file under the configured size cap.

### Scheduling and state

During a run the job targets the most recent completed UTC day (yesterday).
By default it runs daily going forward from the first run; set
`EDEN_ZKILL_ARCHIVE_START=YYYYMMDD` to backfill from a chosen UTC day. Catch-up
is bounded: each run processes at most `EDEN_ZKILL_ARCHIVE_MAX_DAYS` missing
days (default 2, allowed 1..30), with an overall 5-year span guard. Only days
that have fully elapsed in UTC are imported.

The job has a fast path: once yesterday's day marker is recorded, hourly runs
return without making any network request. If `totals.json` has no count for a
recent day, the day stays pending without probing the raw archive or index
(avoiding 404 spam); explicit zero totals are recorded as `empty`. Downloaded
archives and indexes are cached under `EDEN_ZKILL_ARCHIVE_DIR` (default: OS
temp directory, `eden-zkill-archives`) for retries, and
`EDEN_ZKILL_ARCHIVE_MAX_BYTES` (default 512 MiB) caps each raw download.

### Processing

Raw archive entries are streamed, validated and parsed (bad entries are skipped
with warnings and counted), hashes are attached from the compact index, and
entity names are resolved via ESI `/universe/names` in chunks and stored in
`eve_names` when ESI is available. Valid killmails are grouped per solar system
and imported through the existing automatic battle builder
(`ImportKillmailsNoRollup` path), so the standard 15-minute/4-hour
participant-component grouping, skirmish threshold, global killmail
dedupe/merge, valuation cascade, insurance bounds, versioned valuations and
impact scoring all apply. After a day is imported the job runs the baseline
refresh and regional rollup once (best-effort); the hourly `combat` job
continues rollups and recent revaluation.

### Safeguards, retries and idempotency

- Requests go only to the configured allowlisted base (default
  `https://r2z2.zkillboard.com`); dates are validated as `YYYYMMDD` and no
  user-supplied URLs are fetched.
- Downloads use the configured descriptive `EDEN_USER_AGENT`; there are 3
  attempts on `429`/`5xx` honoring `Retry-After` (capped), while `404` returns a
  clear "archive not available" error without retrying.
- Cached files are written atomically (temp file + rename); the streaming
  parser enforces a 200,000 entries/day guard and the raw download cap bounds
  file size.
- Completed days are recorded in KV keys `zkill_archive_day:YYYYMMDD` (JSON
  result), `zkill_archive_last_day` and `zkill_archive_start`; failures are
  recorded at `zkill_archive_error:YYYYMMDD` and retried on the next run.
  Killmail-level dedupe makes retries and overlapping imports safe.

### Configuration

| Variable | Default | Notes |
|---|---|---|
| `EDEN_NO_COMBAT_ARCHIVE` | *(empty)* | Disables the scheduled archive job. |
| `EDEN_COMBAT_ARCHIVE_INTERVAL` | `1h` | Archive job interval; `0` disables. |
| `EDEN_ZKILL_ARCHIVE_BASE` | `https://r2z2.zkillboard.com` | Archive base URL. |
| `EDEN_ZKILL_ARCHIVE_DIR` | *(empty → OS temp dir)* | Cache directory for raw archives and indexes. |
| `EDEN_ZKILL_ARCHIVE_START` | *(empty)* | Optional `YYYYMMDD` start day for backfill. |
| `EDEN_ZKILL_ARCHIVE_MAX_DAYS` | `2` | Max missing days per run (`1..30`). |
| `EDEN_ZKILL_ARCHIVE_MAX_BYTES` | `512 MiB` | Per-download raw archive size cap. |

`EDEN_NO_ZKILL` disables zKillboard entirely (including the archive), and
`EDEN_NO_COMBAT` disables the scheduled combat and archive jobs. On-demand Battle
Import still works when scheduled jobs are disabled. Run the job once with
`go run ./cmd -run combat-archive`; with `EDEN_ZKILL_ARCHIVE_START` it processes
up to `EDEN_ZKILL_ARCHIVE_MAX_DAYS` missing days per invocation.

### Limitations

- The raw archive lacks zKillboard's own `zkb` metadata (for example fitted
  value, points or NPC flags); valuations come from Eden Index's own market
  cascade, and hashes come from the compact daily index.
- The raw archive reflects zKillboard's known killmails; kills never seen by
  zKillboard are absent, and temporary provider gaps appear as missing days or
  count mismatches until the provider catches up.
- Only days fully elapsed in UTC are imported, initial backfill is bounded per
  run, and cached raw/index files are kept for retries without automatic
  pruning, so disk usage must be managed by the operator.

## API reference

| Endpoint | Purpose |
|---|---|
| `POST /api/v1/battles/import` | Queue an import (references, manual killmail payloads, CSV of `killmail_id,hash`). Returns the job. |
| `GET /api/v1/battles/import/{job_id}` | Import job status, progress, warnings, result battle id. |
| `GET /api/v1/battles` | Filtered/sorted battle list with summary totals (`region`, `system`, `from`, `to`, `source`, `min_value`, `max_value`, `min_impact`, `max_impact`, `min_confidence`, `ship_class`, `type_id`, `skirmish`, `q`, `sort`, `limit`, `offset`). |
| `GET /api/v1/battles/{id}` | Full battle detail: valuation, impact, timeline, ship/item breakdowns, participants, killmails, regional context, valuation history, provenance. |
| `GET /api/v1/battles/{id}/killmails` | Paginated killmails with exploded items and attackers. |
| `GET /api/v1/battles/{id}/export?format=csv\|json` | Download battle killmail summary CSV or full JSON. |
| `POST /api/v1/battles/{id}/revalue` | Recompute valuation and impact against current prices. |
| `GET /api/v1/regions/{id}/combat?window=` | Regional combat summary, timeline, systems, top hulls and battles. |
| `GET /api/v1/combat/systems/{id}?window=` | System combat context. |
| `GET /api/v1/combat/overview?window=` | Workspace KPIs, recent battles, top regions, recent imports and data freshness. |
| `GET /api/v1/killmails/{id}` | Single killmail with items, attackers and battle link. |

## Known limitations

- Public ESI killmail endpoints require both the id and the hash; lists of bare
  ids without hashes cannot be fetched.
- zKillboard related references reflect zKillboard's own grouping; merged or
  split fights elsewhere in the cluster can occur. Manual JSON/CSV imports are
  the escape hatch for battle reports from other tools.
- Drop valuations use the same unit prices as destroyed items; no loot
  destruction roll or drop-rate adjustment is modelled beyond ESI's own
  destroyed/dropped quantities.
- Insurance uses basic-to-platinum bounds and an explicit 50% expected-payout
  assumption; actual payouts depend on the policy bought. Payout history is not
  modelled per pilot.
- Blueprint copies and unique/abyssal items may lack a usable market price and
  lower price coverage; they are never silently assigned a plausible value
  without being flagged through `value_basis` and confidence.
- Regional baselines from MER cover only top battles and monthly regional kill
  totals, so rare regions rely on the global fallback with reduced confidence.
- The model is market-valuation and activity based. It does not know about
  strategic objectives, sovereignty objectives, alliance standings or whether a
  fight was considered a victory by its participants.

## Schema additions

Combat tables live in the combat database:
`battles`, `battle_killmails`, `killmail_items`, `battle_participants`,
`battle_valuations`, `battle_impact`, `combat_region_daily`, `combat_baselines`,
`combat_import_jobs`, `combat_raw_payloads`, `insurance_prices`. Shared
reference tables (including `eve_names`, `solar_systems`, `regions` and `types`)
are replicated in the combat database for lookups.

## Jobs

The scheduled `combat` job (default every hour, `EDEN_NO_COMBAT` disables it)
refreshes ESI insurance prices when stale, processes queued import jobs left by
a restart, runs the regional rollup and baseline refresh, and revalues a bounded
number of recent battles (`EDEN_COMBAT_REFRESH_DAYS`,
`EDEN_COMBAT_REFRESH_LIMIT`). `go run ./cmd -run combat` runs it once.

The scheduled `combat-archive` job (default every hour,
`EDEN_COMBAT_ARCHIVE_INTERVAL=1h`; disabled by `EDEN_NO_COMBAT_ARCHIVE`,
`EDEN_NO_ZKILL` or `EDEN_NO_COMBAT`) imports completed UTC days from the
zKillboard R2Z2 archive with the fast path described above.
`go run ./cmd -run combat-archive` runs it once.
