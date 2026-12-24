# Eden Index

Market analysis and trading intelligence for EVE Online. Eden Index pulls
public market data from the EVE Swagger Interface (ESI) for **every region with
a market** — empire space, NPC and sovereign nullsec, Pochven, Zarzakh,
wormhole space and CCP's global PLEX market — plus public contracts, the
Monthly Economic Report, the EVE static data export (SDE), Zkillboard and its
own long-term order-book snapshots. It compares prices across regions and
month over month, values contracts, industry and battles, and serves a React UI
and JSON/CSV API from one Go process.

![stack](https://img.shields.io/badge/backend-Go-00ADD8) ![stack](https://img.shields.io/badge/frontend-React%20%2B%20Vite-61DAFB) ![db](https://img.shields.io/badge/db-SQLite%20%7C%20PostgreSQL-336791)

## Features

### Market and regional analysis

| Page | What it does |
|---|---|
| **Dashboard** | The *Eden Index*, a regional cost-of-goods index (basket price vs Jita), plus its monthly trend, Jita basket inflation, top monthly movers per region, and a hub price board for Jita, Amarr, Dodixie, Hek and Rens. |
| **Market Browser** | Drill down Category → Subcategory → Item over the full EVE market tree. For any region and month: price vs Jita, month-over-month change, median stats per subcategory, 12-month category price-level and vs-Jita trend charts, CSV export. |
| **Item page** | Click-to-copy prices, a 7-day moving-average overlay, day-of-week seasonality, station-level prices/spreads at the five hubs, order-book stats in every region, monthly and 30-day averages, trend and volatility, multi-region history/volume, an **Industry build card** (cost, margin, time, build-vs-buy tree when SDE data is loaded), and a compact forecast card. History is fetched on demand when you open an item. |
| **Regional Compare** | Several items side by side across chosen regions (for example, *is it cheaper in sov null than in Jita?*): price matrix, relative-price chart and monthly trend. |
| **Divergence Heatmap** | Items × regions matrix of % difference from Jita for any market group, with category tree, region picker (saved selections) and a colour-intensity slider. |
| **Cross-Market Gaps** | Compares each region's sell book against the trade hubs and ranks profitable routes by gap, liquidity, order depth and confidence. Includes one-item detail and a live snapshot. |
| **System Threat** | 0–100 vulnerability scores for solar systems from 30 days of MER battles, contract activity, regional production/destruction/bounty figures, security/geometry and optional public Zkillboard activity and hull groups. Includes a constellation map and component/Zkill breakdowns. |
| **Price Forecast** | Damped Holt-trend 30-day forecasts for items with enough trade history, with 80%/95% intervals, predicted sell/buy prices, confidence, uncapped volume and cross-region gaps. |
| **Trade Routes** | Arbitrage between two regions **or two hub stations** (e.g. Jita 4-4 → Amarr VIII), selling instantly into buy orders or listing, with tax/broker fees, demand-capped volume, ISK/m³ and hub-to-hub jump counts/profit per jump. |
| **Regions / Region** | Every region with live order counts and its Eden Index, ISK/m³/unit trade totals over weekly/monthly/quarterly/yearly windows, a Non-PLEX trade total, money-supply share and MER comparison; each region page adds movers, Jita import/export opportunities and an Industry card (local SCI and top build margins). |
| **Economics** | Monthly Economic Report datasets imported automatically: money supply/velocity; mining, production and destruction by security band/region; moon materials; ISK sinks/faucets; commodity faucets; price indices; regional key figures; kill-dump aggregates (`kills_daily`, `kills_region`, `kills_ship`, `battles`). |
| **Appraisal** | Paste inventory/contract/EFT/multibuy text; value at any hub/region with totals at all five hubs, best dump hub, m³, price scaling, daily value history, stored forecast overlays, a build-vs-buy cost toggle for buildable items, and refining/compression calculators. |
| **Price Alerts** | Alerts on sell (p5), sell min or best buy for any item in a region/hub station, stored in the visitor's browser and checked against public order books while a tab is open (optional desktop notifications). Fires once per crossing; optional server webhook for admin-managed alerts. |
| **Watchlist** | Personal browser-stored watchlist with CSV import/export; can replace the site basket for dashboard/ Eden Index evaluation. The site-wide basket (full-history refresh) is managed by the admin. |
| **Data Sources** | Public data-freshness view: job status, last success and next run. |
| **Admin panel** (`/admin`) | Operator login (fail-closed). Run jobs now, manage the site basket, inspect resource usage, ESI budget, history queue, run history, ingestion errors and live server logs. |
| **About** | Goals, feature list, data sources, Q&A on ethics/data access and legal/notices copy. |

### Industry Intelligence

Industry Intelligence builds a recipe graph from the CCP SDE (JSONL archive
via the EVE Ref mirror, or a local ZIP/extracted directory), refreshes ESI
system cost indices daily, and values builds against Eden Index order books.
Built-in assumption profiles (`npc-max`, `engineering-t2`, `casual`, `capital`)
and per-request overrides cover ME/TE, runs, skills, structure/rig/implant
bonuses, fees/taxes, system/region, price basis and invention. See
[docs/methodology-industry.md](docs/methodology-industry.md) for formulas,
assumptions and limitations.

| Page / place | What it does |
|---|---|
| **Industry Overview** (`/industry`) | SDE/system-index freshness, top margin/ROI/profit opportunities, best-ROI summary and navigation to the tools. Shows a clear gate until the SDE has been imported. |
| **Cost Calculator** (`/industry/calculator`, `/industry/calculator/:typeId`) | Item search, profile/override controls, saved/shareable/importable custom profiles, direct or recursive build-vs-buy **Chain Explorer** (collapsible tree with build/buy alternatives, savings, confidence and per-node cost details), material/time/fee/invention breakdown, margin/ROI/ISK-per-hour, confidence, warnings, bottlenecks, price sources, **regional sourcing & build-location comparison** (input sourcing across hubs, freight, candidate systems), and forecast cost bands. |
| **Margins & Opportunities** (`/industry/opportunities`) | Ranked margins, ROI and profit for regularly buildable items (T1/T2/T3 ships, T1/T2 modules/charges/drones/fighters/rigs, T3 subsystems, components, reaction products and structures) with faction/event/deadspace/officer/storyline items excluded; category/profile/region filters, liquidity score and order-book depth, URL-synced views, CSV export, recompute and calculator links. |
| **Blueprints & BPCs** (`/industry/blueprints`) | Blueprint search/details, copy (BPC) valuation with ME/TE, runs, research premium and replacement-cost cap, copy assumptions/limits, and invention information; links to cost the product and start a production plan. |
| **Production Plans** (`/industry/plans`) | Browser-side planning UI: stateless plan API response with build time, job count (SDE max runs), material shopping list with packaged volumes, hauling trips/freight estimate, budget/deadline checks and warnings; optional ME/TE and cargo/freight overrides; JSON import, share links, CSV/JSON export and locally saved plans stay in browser localStorage only. |
| **Item page build card** | Compact cost/margin/time summary for manufacturable items with a link to the full calculator. |

The calculator also shows forecast cost bands derived by propagating stored
input price predictions through the recipe tree (80% and 95% intervals), skill
time bonuses from SDE attribute 1982 with a profile `required_skill_level`
assumption, and warnings for unmet blueprint skill prerequisites. Contract
pages show a separately labelled **modelled BPC value** (with confidence and
research premium) without folding it into canonical market value. See
[docs/methodology-industry.md](docs/methodology-industry.md) for formulas.

Industry data requires the `sde` job (`go run ./cmd -run sde`). The `industry`
job (`go run ./cmd -run industry`) refreshes ESI system cost indices and stored
rankings. Schema tables: `sde_types`, `sde_imports`, `industry_recipe`,
`industry_recipe_input`, `industry_recipe_skill`, `industry_system_index`,
`industry_opportunities`.

### Combat & Battle Intelligence

Combat Intelligence imports public killmails (via ESI/Zkillboard references or
manual ESI-format JSON / `killmail_id,hash` CSV), deduplicates them into
canonical battles, values hulls and items against Eden Index's own regional
order-book snapshots, and scores each fight's regional economic impact with
every component exposed. See
[docs/methodology-combat.md](docs/methodology-combat.md) for sources,
valuation cascade, insurance assumption, deduplication, impact formula and
limitations.

| Page / place | What it does |
|---|---|
| **Combat Overview** (`/combat`) | Battle KPIs, recent battles, top regions by destruction, recent import jobs and status, insurance freshness and rollup state. |
| **Battles** (`/combat/battles`) | Filter/sort/paginate battles by region, system, date, source, value, impact, confidence, ship class or item; URL-synced filters and summary totals. |
| **Battle detail** (`/combat/battles/:id`) | Timeline, paginated killmails with exploded items and attackers, ship/item breakdowns, participants, versioned valuation and basis mix, insurance bounds, coverage/lag confidence, impact components and regional context; revalue, CSV/JSON export and provenance. |
| **Battle Import** (`/combat/import`) | Queue an import from ESI/Zkillboard URLs or `id:hash` references, ESI-format killmail JSON or a `killmail_id,hash` CSV; shows live job status, warnings and result links. |
| **Region combat** | A compact combat panel on every Region page (KPIs, destruction trend, top systems/hulls, recent battles) backed by the regional combat endpoint. |
| **System combat** (`/combat/systems/:id`) | System-level battle history, summary KPIs, top hulls and recent killmails; linked from System Threat and region/battle views. |
| **Item battle losses** | Recent imported battles in which an item was lost, shown on the Item page. |

The scheduled `combat-archive` job automatically imports each completed UTC day
from zKillboard's daily full killmail archive (with bounded catch-up/backfill
via `EDEN_ZKILL_ARCHIVE_START`), and on-demand Battle Import remains available
for references, manual payloads and CSV files. The scheduled `combat` job
refreshes insurance prices, processes queued imports left by a restart, rebuilds
regional rollups/baselines and revalues recent battles. Combat tables live in
the combat database; see [Database architecture](#database-architecture). Schema
tables: `battles`, `battle_killmails`, `killmail_items`, `battle_participants`,
`battle_valuations`, `battle_impact`, `combat_region_daily`, `combat_baselines`,
`combat_import_jobs`, `combat_raw_payloads`, `insurance_prices`.

### Contract mode

The **Markets ⇄ Contracts** slider switches to contract mode (under
`/contracts`). It is an original Go reimplementation inspired by EVE Contract
Radar and uses only public ESI routes (`/contracts/public/...`,
`/universe/names`, `/universe/stations`, `/route`). No login or SSO scopes.

| Page | What it does |
|---|---|
| **Overview** | Contract counts, contract price index (asking vs Jita value by region/category/time), liquidity index (% value sellable at Jita within 7 days), median TTL, margin/TTL distributions, risk-vs-reward scatter and top opportunities. |
| **Opportunities** | Item exchange and auction contracts valued line by line at Jita 4-4, listed or dumped into buy orders, with net profit, margin, time to sell, profit after a one-sigma move, risk, confidence, score, tags/warnings, filters and CSV export. |
| **Contract page** | Valued item lines with Jita velocity, time to sell, volatility and one-sigma move, liquidation curve, assessment/warnings, issuer and locations. |
| **Items vs Market** | Single-item contracts grouped by item: cheapest/median unit ask vs Jita, discount chart, and contract sales (disappeared before expiry). |
| **Time to Liquidate** | Velocity, volatility, 30-day trend, time to sell, days of supply and liquidity bands per item type. |
| **Courier Contracts** | Reward, collateral, volume, high-sec jump count, ISK/jump, ISK/m³ and reward/collateral. |

How contracts are valued and scored:

- **Prices** use Eden Index order books: robust sell (p5) and buy at Jita 4-4,
  falling back to The Forge. Bare blueprint copies have no market price and are
  excluded from value; items the issuer *asks for* add to cost. Thin markets
  are capped at 1.5× the 30-day traded average; items with no Jita trades in 30
  days use best bid or CCP average price.
- **Time to liquidate** uses The Forge 30-day trade history: the first unit
  sells in 1/V days (V = units/day) and the rest at 20% of daily volume so the
  price holds. Item types sell in parallel; the contract is liquidated when its
  slowest type (≥2% of value) is. Forge history for contract items is queued
  automatically after each scan.
- **Risk and score** follow the Contract Radar model: scam keywords, courier
  collateral/reward ratios, singletons/BPCs/abyssals, unpriced lines, large
  outlays, low liquidity, volatility, thin markets, "too good to be true"
  margins and missing history. Score = 35% margin + 25% net profit + 15%
  confidence + 10% liquidity + 10% time left + 5% watchlist − risk.
- **Contract price index** is a √value-weighted geometric mean of asking price ÷
  Jita value over fully priced item exchanges worth at least 1M, excluding
  ratios outside 0.25–4 and researched blueprints (100 = Jita parity), recorded
  per region daily.

### How prices are computed

- **Order-book snapshots**: every order in every region (`/markets/{region}/orders`)
  is reduced per item to min sell, max buy, total stock and a **p5 price** (the
  volume-weighted average of the best 5% of volume on each side). One snapshot
  is kept per day, building long-term history for ~19k items.
- **Monthly rollup**: daily snapshots are averaged per month into a permanent
  table (`snapshot_monthly`); `PruneSnapshots` rolls up affected months before
  deleting old daily rows, so monthly history outlives the daily retention.
- **Trade history**: daily average/high/low/volume from
  `/markets/{region}/history` (~13 months back). Monthly figures are
  **volume-weighted averages**.
- **Outlier filtering**: days more than 3× away from the volume-weighted median
  of surrounding ±15 days are flagged and excluded from averages.
- **Eden Index**: for the watchlist basket, the √-weighted geometric mean of
  each region's price relative to The Forge × 100 (100 = Jita parity).

## Database architecture

Eden Index stores its data in four separate databases instead of one monolithic
file or schema:

| Database | Env DSN | Contents |
|---|---|---|
| **market** | `EDEN_DB_DSN` (default `eden-index.db`) | Core market data, MER/economics, predictions, System Threat, alerts, operational `job_runs`/`ingest_errors`, and shared reference tables. High-volume market time series (`market_snapshots`, `snapshot_monthly`, `market_history`, `mer_series`, `type_predictions`, etc.) stay in this database. |
| **contracts** | `EDEN_CONTRACTS_DSN` | Public contracts, contract items, values, daily contract index. |
| **industry** | `EDEN_INDUSTRY_DSN` | SDE recipe graph, system cost indices, opportunity rankings. |
| **combat** | `EDEN_COMBAT_DSN` | Battles, killmails, items, participants, valuations, impact, daily rollups, baselines, import jobs, raw payload cache and insurance prices. |

Shared reference tables — `regions`, `types`, `solar_systems`, `eve_names` and
`sde_types` — are replicated in every domain database and kept in sync on write;
each database also has a small `kv` table. Services read other domains through
separate database handles, never through cross-database SQL joins, so SQLite
readers and writers stay isolated per domain: for example, a long market
snapshot query or write does not block combat imports or contract scans.

For SQLite, the three secondary files are derived from the market DSN when their
variables are empty by inserting `-contracts`, `-industry` or `-combat` before
the extension: `eden-index.db` becomes `eden-index-contracts.db`,
`eden-index-industry.db` and `eden-index-combat.db` (including `file:` URIs and
query strings; `:memory:` stays in-memory). For PostgreSQL
(`postgres`/`postgresql`/`pgx`), all four DSNs must be provided explicitly
because each domain uses a separate database; startup validation names any
missing variable.

Existing monolithic SQLite databases are migrated once with the split tool:

```bash
cd backend
go run ./cmd/splitdb -source eden-index.db \
  [-out-dir DIR] [-force] [-vacuum=true|false] [-verify-only]
```

`splitdb` moves the contracts/industry/combat tables to the sibling files, leaves
the market database at the source path, copies the shared reference tables into
every domain file, verifies row counts, checkpoints the WAL and vacuums the
source. `-force` overwrites existing target files, so only use it when the source
is still monolithic. Back up all four database files (and any `-wal`/`-shm`
sidecars) before maintenance. Docker users must mount the directory containing
all four SQLite files, not just one file. The monolithic `NewDatabase` path is
retained for tests and compatibility.

## Quick start (development)

Requirements:

- **Go 1.26+** — `backend/go.mod` selects toolchain **1.26.9**; CI and the
  Docker image pin Go **1.26.9**.
- **Node 24 LTS** (or any version satisfying Vite 8's engines
  `^20.19.0 || >=22.12.0`); CI and Docker pin Node **24**.

```bash
# 1. Backend: API on :8080 and background ingestion (four SQLite files auto-created)
cd backend
go run ./cmd

# 2. Frontend dev server on :5173 (proxies /api to :8080)
cd frontend
npm install
npm run dev
```

On first start the backend loads static data (regions, market groups, item
names), then regional order books, then history for the watchlist and the SDE
recipe import (`sde`) after static data is ready. With the default SQLite
configuration the four split database files are created automatically next to
`EDEN_DB_DSN`; an existing monolithic database must be converted once with
`splitdb` (see [Database architecture](#database-architecture)). Watch progress
on **Data Sources** or **Admin**.

### Environment files

The Go binary reads **process environment variables only**; it does **not**
auto-load `.env`. Export variables before a native run (for example
`set -a; . ./.env; set +a` in a POSIX shell, or set them in the service/OS
environment). Docker Compose automatically reads `.env` next to
`docker-compose.yml` and passes the app variables through. In Compose,
`EDEN_BIND`/`EDEN_PORT` are host-port settings only; native runs use
`EDEN_LISTEN`.

### Production build (API + frontend directory)

The frontend is **not embedded** in the Go binary. The binary serves static
files from `EDEN_FRONTEND_DIR` (default `../frontend/dist`, relative to the
working directory):

```bash
cd frontend && npm run build          # outputs frontend/dist
cd ../backend && go build -o eden-index ./cmd
./eden-index                          # serves API + ../frontend/dist on :8080
```

Running the binary from the repository root without setting
`EDEN_FRONTEND_DIR` logs "serving API only". Set
`EDEN_FRONTEND_DIR=/path/to/frontend/dist` if you run it from elsewhere.

Or with Docker (see [Deploying publicly](#deploying-publicly)):

```bash
cp .env.example .env                             # set EDEN_ADMIN_PASSWORD and EDEN_USER_AGENT
docker compose up -d --build                     # SQLite in the eden-data volume (four files)

# PostgreSQL: put these in .env, then start with the profile:
# EDEN_DB_DRIVER=postgres
# EDEN_DB_DSN=postgres://eden:<EDEN_PG_PASSWORD>@db:5432/eden?sslmode=disable
# EDEN_CONTRACTS_DSN=postgres://eden:<EDEN_PG_PASSWORD>@db:5432/eden_contracts?sslmode=disable
# EDEN_INDUSTRY_DSN=postgres://eden:<EDEN_PG_PASSWORD>@db:5432/eden_industry?sslmode=disable
# EDEN_COMBAT_DSN=postgres://eden:<EDEN_PG_PASSWORD>@db:5432/eden_combat?sslmode=disable
docker compose --profile postgres up -d --build
```

The `postgres` profile starts a `postgres:17-alpine` service with a
`pg_isready` healthcheck; `app` has `depends_on` with
`condition: service_healthy` (marked optional so the default SQLite compose
project still validates). Compose does **not** switch the DB driver
automatically — set `EDEN_DB_DRIVER` and all four DSNs in `.env` (PostgreSQL
requires four separate databases). The Postgres port is not published to the
host.

### CLI helpers

Run from `backend/` (or use `go -C backend`):

```bash
go run ./cmd -run static      # one job and exit
go run ./cmd -run sde         # download/import EVE SDE recipe graph
go run ./cmd -run industry    # refresh ESI system indices + stored rankings
go run ./cmd -run combat      # insurance refresh, queued imports, rollups, recent revaluation
go run ./cmd -run combat-archive  # import completed UTC day(s) from the zKillboard daily archive
go run ./cmd -run mer         # import local/remote Monthly Economic Reports
go run ./cmd -run contracts   # scan public contracts
# jobs: static|snapshots|history|prices|rollup|contracts|sweep|mer|crossmarket|
#       prediction|vulnerability|zkill|sde|industry|combat|combat-archive
go run ./cmd -print-schema postgres   # print full PostgreSQL schema (matches database/schema.sql)
go run ./cmd/splitdb -source eden-index.db  # split an existing monolithic SQLite database
```

Regenerate the schema snapshot after schema changes:
`go -C backend run ./cmd -print-schema postgres > database/schema.sql` (CI
checks that it matches).

Scheduled jobs (in-process; all wait for the first successful `static` load;
`EDEN_NO_INGEST=1` disables the scheduler):

| Job | Default interval | Notes |
|---|---|---|
| `static` | 168h | ESI regions, market groups, types and global prices. |
| `snapshots` | 1h | Regional order books, daily snapshot retention, triggers `sweep`. |
| `history` | 6h | Tracked basket history. |
| `prices` | 24h | Global average/adjusted prices. |
| `rollup` | 6h | Daily snapshots → permanent monthly averages. |
| `sweep` | 24h | Top-N item history per region (`EDEN_HISTORY_SWEEP`). |
| `mer` | 12h | Local MER folders and EVE Ref mirror/backfill (`EDEN_NO_MER` disables). |
| `contracts` | 30m | Public contract scan, valuation, indexes, pruning (`EDEN_NO_CONTRACTS` or interval 0 disables). |
| `crossmarket` | 6h | Stored region-vs-hub gaps. |
| `prediction` | 6h | Stored 30-day forecasts. |
| `vulnerability` | 24h | System Threat scores. |
| `zkill` | 24h | Top systems Zkillboard enrichment (`EDEN_NO_ZKILL` or limit 0 disables). |
| `sde` | 168h | SDE JSONL/zip import into Industry recipe tables (`EDEN_NO_SDE` disables). |
| `industry` | 24h | ESI system cost indices and stored rankings (`npc-max`, `engineering-t2` for The Forge by default). |
| `combat` | 1h | ESI insurance refresh (when stale), queued battle imports, regional rollups/baselines and bounded recent-battle revaluation (`EDEN_NO_COMBAT` disables). |
| `combat-archive` | 1h | Automatic daily zKillboard R2Z2 archive import of completed UTC day(s); fast-path with no network once yesterday is complete (`EDEN_NO_COMBAT_ARCHIVE`, `EDEN_NO_ZKILL` or `EDEN_NO_COMBAT` disables). |

Run a single job with `go run ./cmd -run <job>` (for example `-run sde` or
`-run industry`); see [docs/OPERATIONS.md](docs/OPERATIONS.md) for cadence,
retention and ownership.

## Configuration

All settings are environment variables; `.env.example` lists them with
comments. Selected defaults:

| Variable | Default | Notes |
|---|---|---|
| `EDEN_LISTEN` | `:8080` | HTTP listen address (native/container). Use `127.0.0.1:8080` natively behind a proxy. |
| `EDEN_FRONTEND_DIR` | `../frontend/dist` | Built frontend directory to serve (optional). |
| `EDEN_DB_DRIVER` | `sqlite` | `sqlite` or `postgres`. |
| `EDEN_DB_DSN` | `eden-index.db` | Market database SQLite file path or PostgreSQL DSN. |
| `EDEN_CONTRACTS_DSN` | derived (`eden-index-contracts.db`) | Contracts database DSN. Required explicitly for PostgreSQL. |
| `EDEN_INDUSTRY_DSN` | derived (`eden-index-industry.db`) | Industry database DSN. Required explicitly for PostgreSQL. |
| `EDEN_COMBAT_DSN` | derived (`eden-index-combat.db`) | Combat database DSN. Required explicitly for PostgreSQL. |
| `EDEN_USER_AGENT` | generic | **Set** to include contact info as FC (formerly CCP) requests. |
| `EDEN_ESI_BASE` | `https://esi.evetech.net` | ESI base URL. |
| `EDEN_ESI_RPS` · `EDEN_ESI_CONCURRENCY` | `15` · `8` | ESI request budget. |
| `EDEN_SNAPSHOT_INTERVAL` | `1h` | Order-book refresh interval. |
| `EDEN_HISTORY_INTERVAL` | `6h` | Watchlist history refresh check. |
| `EDEN_STATIC_INTERVAL` | `168h` | Static data refresh. |
| `EDEN_SNAPSHOT_RETAIN_DAYS` | `120` | Daily snapshot retention (`0` disables pruning; months are rolled up first). |
| `EDEN_ALERT_WEBHOOK` | *(empty)* | Discord/Slack-compatible webhook for fired alerts. |
| `EDEN_ADMIN_USER` | `admin` | Admin panel login name. |
| `EDEN_ADMIN_PASSWORD` | *(generated)* | Admin password; if empty a random one is generated at startup and logged. Admin is never open without credentials. |
| `EDEN_ADMIN_TOKEN` | *(empty)* | Optional static script token (`X-Admin-Token` or `Authorization: Bearer`). |
| `EDEN_TRUST_PROXY` | *(empty)* | `1` behind a trusted proxy: use `X-Forwarded-For`/`X-Real-IP`/`X-Forwarded-Proto` for client IPs, Secure cookies and HSTS. |
| `EDEN_RATE_LIMIT` · `EDEN_RATE_BURST` | `10` · `60` | Per-IP API token bucket (0 disables rate limiting). Expensive endpoints cost more. |
| `EDEN_API_CONCURRENCY` | `16` | In-flight API cap; returns `429` + `Retry-After` when saturated. |
| `EDEN_CORS_ORIGIN` | *(none)* | Extra origin allowed cross-site; bundled frontend is same-origin and needs none. |
| `EDEN_HISTORY_SWEEP` | `150` | Daily history for top N ordered items per region (`0` = off). |
| `EDEN_NO_MER` · `EDEN_MER_BASE` · `EDEN_MER_BACKFILL` · `EDEN_MER_DIR` | mirrors / `12` / `../MER` | MER importer toggle, base (EVE Ref default), first-run/backfill months and local extracted reports folder. |
| `EDEN_NO_CONTRACTS` · `EDEN_CONTRACT_REGIONS` · `EDEN_CONTRACT_INTERVAL` | hubs / `30m` | Toggle, comma-separated region ids or `all`, and scan interval (`0` disables). |
| `EDEN_CONTRACT_ITEM_BUDGET` · `EDEN_CONTRACT_ALERT_PROFIT` | `4000` · `0` | Per-scan item-list fetch budget and optional webhook alert threshold. |
| `EDEN_NO_ZKILL` · `EDEN_ZKILL_BASE` · `EDEN_ZKILL_RPS` · `EDEN_ZKILL_LIMIT` | `1` rps / `300` | Zkillboard enrichment toggle/base/rate/limit (`0` limit disables). `EDEN_NO_ZKILL` also disables the daily archive job. |
| `EDEN_NO_SDE` | *(empty)* | `1` disables the SDE recipe importer (existing data still served). |
| `EDEN_SDE_URL` | EVE Ref SDE JSONL mirror | `https://data.everef.net/ccp/sde/eve-online-static-data-latest-jsonl.zip` |
| `EDEN_NO_COMBAT` · `EDEN_COMBAT_INTERVAL` · `EDEN_COMBAT_IMPORT_LIMIT` | interval `1h` / limit `2000` | Enable/disable the scheduled combat and archive jobs, the combat interval, and maximum killmails per import job. On-demand Battle Import still works when scheduled jobs are disabled. |
| `EDEN_COMBAT_REFRESH_DAYS` · `EDEN_COMBAT_REFRESH_LIMIT` | `45` · `50` | Recent-battle revaluation lookback window and per-run battle cap. |
| `EDEN_NO_COMBAT_ARCHIVE` | *(empty)* | `1` disables the scheduled zKillboard archive job (`EDEN_NO_ZKILL` and `EDEN_NO_COMBAT` also disable it). |
| `EDEN_COMBAT_ARCHIVE_INTERVAL` | `1h` | Archive job interval (`0` disables). |
| `EDEN_ZKILL_ARCHIVE_BASE` | `https://r2z2.zkillboard.com` | R2Z2 archive base URL. |
| `EDEN_ZKILL_ARCHIVE_DIR` | OS temp dir | Cache directory for raw archives and hash indexes (default `eden-zkill-archives` in the OS temp dir). |
| `EDEN_ZKILL_ARCHIVE_START` | *(empty)* | Optional `YYYYMMDD` UTC day to backfill from instead of starting at yesterday. |
| `EDEN_ZKILL_ARCHIVE_MAX_DAYS` | `2` | Max missing archive days processed per run (`1..30`). |
| `EDEN_ZKILL_ARCHIVE_MAX_BYTES` | `512 MiB` | Per-download size cap for raw archives. |
| `EDEN_SDE_DIR` | *(empty)* | Local SDE `.zip` or extracted directory; takes precedence over `EDEN_SDE_URL`. |
| `EDEN_SDE_CACHE` | OS temp dir | Downloaded archive cache path (default `eden-index-sde-latest.jsonl.zip` in temp). |
| `EDEN_NO_INGEST` | *(empty)* | `1` = API only, no background jobs. |

**Compose-only** variables (not read by the Go binary): `EDEN_BIND` (host
interface, default `0.0.0.0`; set `127.0.0.1` behind a proxy), `EDEN_PORT`
(host port, default `8080`), `EDEN_MEM_LIMIT` (`2g`) and `EDEN_PG_PASSWORD`.
The app inside the container always listens on `:8080` (`EDEN_LISTEN`) with the
frontend at `/app/frontend`.

## REST API

Endpoints use `/api/v1` (plus `GET /healthz`); methods are listed. JSON unless
noted; add `format=csv` to `groups/{id}`, `market`, `types/{id}/compare`,
`arbitrage` and `contracts/opportunities` where supported.

### Health and market

| Endpoint | Description |
|---|---|
| `GET /healthz` · `GET /api/v1/health` | Readiness/liveness with a 2 s database ping: 200 `{"ok":true,"database":"ok",...}` or 503 when the database is unavailable. `/healthz` is used by Docker/monitors; `/api/v1/health` is the API alias. |
| `GET /api/v1/status` | Public data freshness (last job successes/next runs, rows, job schedule, Tranquility status); no errors/logs. |
| `GET /api/v1/market?region=X&category=Y&month=YYYY-MM` | Items under a market group in a region: price, vs Jita, monthly avg, MoM. |
| `GET /api/v1/groups` · `GET /api/v1/groups/{id}?region=&month=` | Market tree (flat) · group overview. |
| `GET /api/v1/groups/{id}/trend?region=&months=` | Monthly category price level and region-vs-Jita ratio. |
| `POST /api/v1/groups/{id}/history` · `POST /api/v1/market/history` | Queue missing trade-history fetches for a group/market page. |
| `GET /api/v1/regions` · `GET /api/v1/months` | Regions with market stats · months with history. |
| `GET /api/v1/regions/trade?period=week\|month\|quarter\|year` | ISK, units and m³ traded per region/total, money supply and MER trade value. |
| `GET /api/v1/types/search?q=` · `GET /api/v1/types?ids=` · `GET /api/v1/types/{id}` | Item search · bulk lookup · details. |
| `POST /api/v1/types/resolve {text}` · `POST /api/v1/types/details` · `POST /api/v1/types/{id}/details` | Resolve CSV/list names/ids · refresh type details (batched/per type). |
| `GET /api/v1/types/{id}/compare` | Item across all regions (queues history fetch). |
| `GET /api/v1/types/{id}/history?regions=&days=` · `POST /api/v1/types/{id}/history {regions}` | Daily trade history (outliers excluded) · queue history fetches. |
| `GET /api/v1/types/{id}/monthly?regions=` · `GET /api/v1/types/{id}/snapshots?regions=&days=` | Monthly aggregates · daily order-book snapshots. |
| `GET /api/v1/prices?types=&regions=` | Current order-book stats matrix (`regions` may include hub station ids). |
| `GET /api/v1/hubs` · `GET /api/v1/movers?region=&month=` | Trade hubs · monthly gainers/decliners/most traded. |
| `GET /api/v1/heatmap?group=&regions=&max=` · `GET /api/v1/arbitrage?...` | Divergence matrix · trade opportunities (`from`, `to`, `mode=instant\|list`, `tax`, `broker`, `min_margin`). |
| `GET /api/v1/crossmarket/gap?typeId=&regionId=&hubId=` · `GET /api/v1/crossmarket/gaps?...` | Region-vs-hub sell-book gaps with fees/liquidity/confidence; live lookup and stored ranked list. |
| `GET /api/v1/system/vulnerability/{id}` · `GET /api/v1/system/vulnerability?...` | Live/30-day vulnerability score with MER/Zkill breakdowns, or stored leaderboard. |
| `GET /api/v1/prediction/{typeId}/{regionId}` · `GET /api/v1/predictions?...` | 30-day damped-Holt forecast with 80/95% intervals and cross-region gaps; stored predictions. |
| `GET /api/v1/index?months=&types=` | Eden Index per region (+ monthly series); `types=` up to 200 ids evaluates a custom basket. |
| `POST /api/v1/appraisal {text, location, price_percent, refine_yield}` · `POST /api/v1/appraisal/history {text, location, days, price_percent}` | Value a pasted item list at a hub/region (with refining/compression and stored forecasts) and hub totals · daily value history. |
| `GET /api/v1/economics/summary` · `GET /api/v1/economics/series?dataset=&from=&to=&bucket=day\|month&agg=sum\|avg\|last&metrics=&keys=` | MER datasets (`money_supply`, `mpd`, `mining_band`, `mining_region`, `moon_class`, `moon_region`, `sinks_faucets`, `commodity_faucets`, `indices`, `region_figures`, `kills_daily`, `kills_region`, `kills_ship`, `battles`). |
| `GET /api/v1/tracked` | Site basket (read-only). |

### Contracts

| Endpoint | Description |
|---|---|
| `GET /api/v1/contracts/config` | Scanner settings and job state. |
| `GET /api/v1/contracts/overview?region=&mode=list\|instant&tax=&broker=` | Contract stats, indexes, distributions, risk/reward points, top opportunities. |
| `GET /api/v1/contracts/opportunities?region=&type=&min_profit=&min_margin=&max_ttl=&max_risk=&max_cost=&q=&sort=` | Scored contracts (`format=csv` supported). |
| `GET /api/v1/contracts/index?days=` · `GET /api/v1/contracts/items?region=&q=` · `GET /api/v1/contracts/liquidity?region=` | Daily index series · items vs market · time to liquidate. |
| `GET /api/v1/contracts/{id}` | One contract with valued lines and liquidation curve. |

### Industry Intelligence

| Endpoint | Description |
|---|---|
| `GET /api/v1/industry/profiles` | Built-in profiles and structure definitions. |
| `GET /api/v1/industry/overview?region=&profile=&limit=` | SDE/system-index status and top margin/ROI/profit opportunities. |
| `GET /api/v1/industry/recipes?type_id=&blueprint_id=&activity=` | Stored recipe graph lookup. |
| `GET /api/v1/industry/items/{type_id}` | Item summary with recipe/industry availability. |
| `POST /api/v1/industry/cost` · `POST /api/v1/industry/tree` | Cost/margin/time/breakdown result (includes cost tree) · cost tree view; body ≤16 KB with type id, quantity and overrides. |
| `GET /api/v1/industry/margin?region=&profile=&sort=&limit=&recompute=` | Stored ranked margins/ROI/profit, or recompute on demand. |
| `GET /api/v1/industry/history?type_id=&region=&profile=&days=&...` | Daily build-cost/margin history from stored snapshots. |
| `GET /api/v1/industry/forecast?type_id=&region=&profile=&horizon=&...` | Current build cost, propagated input-price forecast cost bands (80%/95%), predicted margin/ROI/profit and ±20% input sensitivities. |
| `GET /api/v1/industry/sourcing?type_id=&region=&profile=&mode=&...` | Input sourcing across hub regions (freight-adjusted, landed cost, recommended source), candidate build locations ranked by margin/cost, and logistics volume/trip estimate. |
| `POST /api/v1/industry/plan` | Production plan with jobs, shopping list with volumes, hauling trips/freight estimate, time, budget/deadline checks. |
| `GET /api/v1/industry/blueprints/{blueprint_type_id}/bpc-value?...` | Blueprint-copy valuation with ME/TE, runs, research premium and replacement cap. |

### Combat & Battle Intelligence

| Endpoint | Description |
|---|---|
| `POST /api/v1/battles/import` | Queue an async import (references, manual killmail payloads, or CSV; ≤512 KiB body, bounded killmail count). Returns the job. |
| `GET /api/v1/battles/import/{job_id}` | Import job status/progress/warnings and result battle id. |
| `GET /api/v1/battles?region=&system=&from=&to=&source=&min_value=&max_value=&min_impact=&max_impact=&min_confidence=&ship_class=&type_id=&skirmish=&q=&sort=&limit=&offset=` | Filtered/sorted battle list with summary totals. |
| `GET /api/v1/battles/{id}` | Full battle detail: valuation, impact, timeline, breakdowns, participants, killmails, regional context, valuation history and provenance. |
| `GET /api/v1/battles/{id}/killmails?sort=time\|value&order=&limit=&offset=` | Paginated killmails with exploded items and attackers. |
| `GET /api/v1/battles/{id}/export?format=csv\|json` | Battle killmail summary CSV or full JSON export. |
| `POST /api/v1/battles/{id}/revalue` | Recompute valuation and impact against current prices/insurance. |
| `GET /api/v1/regions/{id}/combat?window=` | Regional combat summary, timeline, top systems/hulls and recent battles. |
| `GET /api/v1/combat/systems/{id}?window=` | System combat context. |
| `GET /api/v1/combat/overview?window=` | Combat workspace overview/KPIs, recent imports, insurance/rollup freshness. |
| `GET /api/v1/killmails/{id}` | Single killmail with items, attackers and battle link. |

**Admin** endpoints (`/api/v1/admin/...`) need the session cookie from
`POST /api/v1/admin/login {username, password}` or the `EDEN_ADMIN_TOKEN`
header: `GET /admin/session`, `POST /admin/logout`, `GET /admin/status`,
`GET /admin/logs?q=&limit=`, `POST /admin/jobs/{name}/run`,
`POST /tracked`, `DELETE /tracked/{id}`, `POST /tracked/import`,
`GET/POST /alerts`, `DELETE /alerts/{id}`.

## Project layout

```text
backend/
  cmd/main.go                 entry point, flags (-run, -print-schema), worker wiring
  cmd/splitdb/                one-time SQLite monolith splitter (market + contracts/industry/combat files)
  internal/config/            env configuration, strict validation, split DSN derivation
  internal/ingestion/         ESI client, rate limiter, SDE/MER/contract/Zkill/industry jobs,
                              daily zKillboard archive importer (zkill_archive.go), scheduler, history queue
  internal/service/           database layer (SQLite/Postgres), schema_split.go domain schemas, stores.go
                              four-domain handles, analysis, contracts, industry engine/store, log buffer
  internal/api/               REST handlers, middleware, auth, static frontend serving
frontend/src/
  pages/                      Dashboard, MarketBrowser, Item, Compare, Heatmap, Trade, CrossMarket,
                              Vulnerability, Prediction, Regions, Region, Economics, Watchlist, Alerts,
                              Appraisal, Status, Admin, About
  pages/contracts/            contract mode: Overview, Opportunities, Detail, Items, Liquidity, Couriers
  pages/industry/             Overview, Calculator, Opportunities, Blueprints, Plans (+ shared helpers)
  pages/combat/               Overview, Battles, Battle, Import, System (+ shared helpers)
  components/                 Layout, search, tables, selectors, IndustryBuildCard, chart helpers
  local.js                    browser-only watchlist and price alerts (localStorage)
database/schema.sql           full PostgreSQL schema snapshot (auto-applied on startup for monolithic/tests;
                              split deployments render per-domain schemas from the same Go DDL)
docs/                         OPERATIONS.md, methodology-industry.md, methodology-combat.md, SECURITY-REVIEW.md, plans/
.github/                      CI, Dependabot, issue/PR templates, CODEOWNERS
MER/                          local MER reports (ignored; README tracked)
```

### Schema and data tables

The full schema is generated from the Go DDL into `database/schema.sql` and
per-domain schemas are rendered from the same Go DDL and applied idempotently on
startup for both SQLite and PostgreSQL. In a split deployment, schema tables
span the four domain databases described under
[Database architecture](#database-architecture); shared reference tables
(`regions`, `types`, `solar_systems`, `eve_names`, `sde_types` and small `kv`)
are created in every domain. `database/schema.sql` remains the complete
(monolithic) PostgreSQL schema snapshot produced by `-print-schema postgres`.
Monolithic mode (`NewDatabase`) is retained for tests and compatibility. Key
tables:
`regions`, `market_groups`, `types`, `type_details`, `market_snapshots`,
`snapshot_monthly`, `market_history`, `daily_history`, `monthly_history`,
`mer_series`, `solar_systems`, `contracts`/`contract_items`/`contract_values`,
`contract_index_daily`, `crossmarket_gaps`, `type_predictions`,
`system_vulnerability`, `system_zkill`, `alerts`, `tracked_types`,
`job_runs`, `ingest_errors`, and the Industry Intelligence tables: **`sde_types`, `sde_imports`, `industry_recipe`,
`industry_recipe_input`, `industry_recipe_skill`, `industry_system_index`,
`industry_opportunities`, and the Combat & Battle Intelligence tables:
**`battles`, `battle_killmails`, `killmail_items`, `battle_participants`,
`battle_valuations`, `battle_impact`, `combat_region_daily`, `combat_baselines`,
`combat_import_jobs`, `combat_raw_payloads`, `insurance_prices`**.

## Tests

```bash
cd backend
go vet ./...
go test ./...
cd ../frontend
npm test       # pure-JS helper tests via node --test, no extra deps
npm run lint
# optionally against PostgreSQL (drops Eden Index tables in that database!):
EDEN_TEST_PG_DSN="postgres://eden:eden@localhost:5432/eden_test?sslmode=disable" go test ./internal/service/
```

CI also runs `govulncheck ./...`, `npm audit --omit=dev --audit-level=high`,
the schema drift check, Compose config validation and the Docker build.

## Notes & limitations

- **PLEX** trades on CCP's global PLEX market (ESI region `19000001`), not
  regional order books. Eden Index seeds it as a region, tracks PLEX as an item,
  values it through the normal endpoints, and reports Non-PLEX trade totals so
  the global book does not distort regional comparisons.
- Only **public** data is used. Orders inside private citadels are not visible
  to ESI public endpoints.
- Region-wide comparisons aggregate all stations in a region; the five empire
  hub stations are additionally tracked at station level.
- **Contracts**: only public contracts are visible without login (no
  character/corporation/alliance-only contracts). Courier routes to/from player
  structures cannot be resolved; auctions are valued at buyout or starting bid
  when there is none (bids are not fetched yet).
- **Industry**: results depend on the imported SDE version, stored order-book
  snapshots, CCP global prices and profile assumptions. Formulas, SCI fallback,
  invention per-success amortization and the BPC model are documented in
  [docs/methodology-industry.md](docs/methodology-industry.md). This is not
  financial advice; verify in game.
- **Combat archive**: daily zKillboard R2Z2 archives are community killboard data
  (not official CCP/FC data) and lack zKillboard's own `zkb` metadata; hashes
  come from the daily compact index. Only fully elapsed UTC days are imported,
  initial backfill is bounded per run, and cached raw archives are retained for
  retries without automatic pruning (prune manually or set
  `EDEN_ZKILL_ARCHIVE_DIR`). See
  [docs/methodology-combat.md](docs/methodology-combat.md).
- **Provider mirrors**: Major data is from public ESI, EVE Ref mirrors (MER and
  SDE), Zkillboard (API and R2Z2 daily archive) and the operator's own snapshots.
  Attribution and terms are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Operations, backup and local cleanup

See [docs/OPERATIONS.md](docs/OPERATIONS.md) for the runbook: health checks,
jobs/cadence, SQLite/PostgreSQL backup and restore, WAL checkpoint/VACUUM
guidance, retention, release/security checklists and workspace hygiene.

Highlights for local workspaces:

- **Four SQLite files.** The default deployment uses the market database
  (`EDEN_DB_DSN`) plus `-contracts`, `-industry` and `-combat` sibling files.
  Back up all four `.db` files and any `-wal`/`-shm` sidecars together; a
  monolithic database must be converted once with `go run ./cmd/splitdb`.
- **Never delete a SQLite `-wal` file** without stopping the writer and
  checkpointing or confirming a complete backup; back up the main `.db` and
  any `-wal`/`-shm` sidecars consistently (or use SQLite `.backup`/`pg_dump`).
  Verify backups with `PRAGMA integrity_check` / a test restore.
- **Archive cache.** Cached zKillboard raw archives live under
  `EDEN_ZKILL_ARCHIVE_DIR` (default OS temp dir) and are kept for retries
  without automatic cleanup; monitor disk use and prune old `raw-*.json` /
  `index-*.json` files manually.
- The audit found ignored local artifacts in this workspace (not tracked):
  the active `backend/eden-index.db` (~968 MB), an older `data/eden-index.db`
  (~512 MB), old binaries (`backend/eden-index.exe`,
  `backend/eden-index.old.exe`), MER archives (~650 MB including a duplicate
  `EVEOnline_MER_202609 (1).zip`) and `node_modules`/`dist`. The importer reads
  extracted MER folders, not local ZIPs; after verifying the active DB and
  needed extracted months, dedupe/archive old ZIPs, stale DBs and unused
  binaries. Do not delete working files blindly; see OPERATIONS.md for steps.

## Deploying publicly

1. `cp .env.example .env` and set at least `EDEN_ADMIN_PASSWORD` (long and
   random) and `EDEN_USER_AGENT` (your real contact).
2. Put a TLS-terminating reverse proxy in front, for example Caddy:
   ```
   eden.example.com {
       reverse_proxy 127.0.0.1:8080
   }
   ```
   For Compose set `EDEN_BIND=127.0.0.1` and `EDEN_TRUST_PROXY=1` in `.env`
   (native: `EDEN_LISTEN=127.0.0.1:8080` and `EDEN_TRUST_PROXY=1`). The app is
   only reachable through the proxy and sees real client IPs.
3. `docker compose up -d --build` (add `--profile postgres` with the DB env
   lines above for PostgreSQL). The container runs as non-root with a read-only
   root filesystem, no Linux capabilities, memory/PID limits and a
   `/healthz`-based healthcheck that treats HTTP errors/503 as unhealthy.
4. Sign in at `https://eden.example.com/admin`.
5. Back up the `eden-data` volume (all four SQLite files and sidecars) or the
   `eden-pg` volume/PostgreSQL databases with `pg_dump`; test a restore
   periodically.
6. Follow [docs/OPERATIONS.md](docs/OPERATIONS.md) and
   [docs/SECURITY-REVIEW.md](docs/SECURITY-REVIEW.md).

Report vulnerabilities per [SECURITY.md](SECURITY.md).

## Privacy

Visitors have no accounts. Watchlists, price alerts, appraisal history,
dashboard layouts, theme and menu selections are stored in the visitor's own
browser (localStorage); the server keeps no visitor profiles. Browser actions
send the minimum needed to compute a response (item ids/quantities, appraisal
text, contract/watchlist filters) to the public API; appraisals and plan inputs
are not logged or persisted as visitor data. Access logs record method, full
request URI, status and duration for slow (>500 ms) or failed API calls without
client IPs; client IPs are used for rate limiting, and admin login attempts
log IP/username in the admin log. See [docs/SECURITY-REVIEW.md](docs/SECURITY-REVIEW.md).

## License, attribution and disclaimers

Eden Index is free, open-source software under the [MIT License](LICENSE).
Vibecoded by [Larrett G Yassavi](https://evewho.com/character/2112358875) using
various AI software and tools.

EVE Online and all related names, logos and materials are trademarks and
intellectual property of Fenris Creations (FC) and of CCP hf. (CCP Games,
originally Crowd Control Productions). Eden Index is an unofficial fan project,
not affiliated with, sponsored or endorsed by Fenris Creations or CCP, and is
not responsible for its content or use.

Data and upstream credits (full details in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)):

- **EVE Swagger Interface (ESI)** and **images.evetech.net** — public game
  data and item images from FC/CCP (<https://developers.eveonline.com/>).
- **EVE Ref** (<https://everef.net/>, data at <https://data.everef.net/>) —
  mirrors of the CCP/Fenris Creations **Static Data Export (SDE)** JSONL
  archive and **Monthly Economic Report (MER)** archives.
- **Zkillboard** (<https://zkillboard.com/>) — public system killboard
  aggregates for optional System Threat enrichment, kill/related reference
  resolution and the public R2Z2 daily full killmail archive used by automatic
  Combat Intelligence imports (<https://zkillboard.com/api/docs/#archives>).
- **EVE Contract Radar** — upstream inspiration for contract-mode valuation,
  risk and opportunity scoring; see notices for license/credit notes.
- Open-source dependencies listed in `backend/go.mod` and
  `frontend/package.json` (React, Vite, Recharts, `pgx`, `modernc.org/sqlite`,
  etc.).
