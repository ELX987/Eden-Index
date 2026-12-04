# Eden Index

Market analysis for EVE Online. Eden Index pulls public market data from the
EVE Swagger Interface (ESI) for **every region with a market**, including
empire space, NPC and sovereign nullsec, Pochven, Zarzakh (Yasna Zakh) and
wormhole space where public structures trade. It then compares prices across
regions and month over month.

![stack](https://img.shields.io/badge/backend-Go-00ADD8) ![stack](https://img.shields.io/badge/frontend-React%20%2B%20Vite-61DAFB) ![db](https://img.shields.io/badge/db-SQLite%20%7C%20PostgreSQL-336791)

## Features

| Page | What it does |
|---|---|
| **Dashboard** | The *Eden Index*, a regional cost-of-goods index (basket price vs Jita), plus its monthly trend, Jita basket inflation, top monthly movers per region, and a hub price board for Jita, Amarr, Dodixie, Hek and Rens. |
| **Market Browser** | Drill down Category → Subcategory → Item over the full EVE market tree. For any region and month: price vs Jita, month-over-month change, median stats per subcategory, 12-month category price-level and vs-Jita trend charts, CSV export. |
| **Item page** | Click-to-copy prices for pasting into the EVE client, a 7-day moving-average overlay, a day-of-week seasonality chart (price and volume by weekday vs the rest of the week), station-level prices and spreads at the five trade hubs, plus order-book stats in every region (robust p5 sell, best buy, stock, vs Jita), monthly and 30-day averages, 30-day trend and volatility (std-dev of daily returns), sell-price-by-region chart, multi-region daily/monthly price history, volume chart and monthly table. History is fetched on demand when you open an item. |
| **Regional Compare** | Several items side by side across chosen regions (for example, *is it cheaper in sov null than in Jita?*): price matrix, relative-price chart, monthly trend. |
| **Divergence Heatmap** | Items × regions matrix of % difference from Jita for any market group. A hierarchical category tree with search and subcategory chips, a region picker (show/hide any region, with saved selections), and a percentage colour-intensity slider. |
| **Cross-Market Gaps** | Compares the sell book of a region against each trade hub and ranks profitable buy-hub/sell-region routes by gap, liquidity, order depth and confidence. Includes one-item detail and a live snapshot. |
| **System Threat** | 0-100 vulnerability scores for solar systems, built from the last 30 days of MER battles, contract activity and regional production/destruction/bounty figures, plus public Zkillboard system totals and ship-group composition (kills, ISK destroyed, capital/supercapital/black-ops and mining/ratting hull activity, estimated for the last 30 days). A constellation map plus component and Zkill breakdowns. |
| **Price Forecast** | Damped Holt-trend forecasts of the 30-day average for items with enough trade history, with 80% and 95% model intervals, predicted sell/buy prices, a confidence score, uncapped units/day volume, and live cross-region price gaps. The item page carries a compact forecast card. |
| **Trade Routes** | Arbitrage finder between two regions **or two hub stations** (e.g. Jita 4-4 → Amarr VIII), either selling instantly into buy orders or listing. Accounts for tax and broker fees, caps listing volume by known demand, and shows ISK/m³. Hub-to-hub routes show safest/shortest jump counts and profit per jump. |
| **Regions** | Every region with live order counts and its Eden Index, plus ISK, m³ and units traded (all regions and per region), a **Non-PLEX trade total**, and the share of the total ISK money supply traded, over a weekly, monthly, quarterly or yearly window, next to the official MER trade value. CCP's Global PLEX Market is included as its own region so PLEX is priced and tracked; the non-PLEX split removes it from the totals. Each region page shows the same totals, movers, and import/export opportunities against Jita. |
| **Economics** | The Monthly Economic Report (MER) from Fenris Creations (FC, formerly CCP), imported automatically: money supply and velocity; mining of asteroid ore, ice, moon materials and gas by security band and region; production and destruction values; kills, ISK lost and the most destroyed hulls (aggregated from the MER kill dump); ISK sinks and faucets; commodity faucets; CCP's price indices; and per-region key figures. |
| **Appraisal** | Paste an inventory or contract window, an EFT fitting, a multibuy list or `qty name` lines. It values everything at any hub or region, shows totals at all five hubs (where to sell), the best hub to dump each item into buy orders, and the total m³. A price-percentage control scales every regional price; a historical chart values the same basket over 30/90/365 days; stored forecasts add predicted totals and per-item upside; and refining/compression calculators show ore and ice outputs (at a chosen yield) and the cheapest compressed ore/ice/gas source for input minerals and byproducts (1:1 quantity, with real volume savings). |
| **Price Alerts** | Alerts on sell (p5), sell min or best buy for any item in a region or hub station, such as "Large Skill Injector drops below 700M in Jita 4-4". They are **stored in the visitor's browser** and checked against the public order books while a tab is open (optional desktop notifications). They fire once per crossing. |
| **Watchlist** | A personal watchlist **stored in the visitor's browser**, with CSV import/export. It can replace the site basket for the dashboard's Jita basket and Eden Index evaluation. The site-wide basket (items whose full history is refreshed every cycle) is managed by the admin. |
| **Data Sources** | Public data-freshness view: job status, last success and next run. |
| **Admin panel** (`/admin`) | Operator login. Run jobs now, manage the site basket (with CSV import), resource usage (memory, goroutines, DB size, cache, rate-limited clients), ESI budget, history queue, run history, ingestion errors and a live server log. |
| **About** | Goals, features, credits, Q&A on data access and ethics, and the legal / AI-usage notice. |

### Contract mode

The **Markets ⇄ Contracts** slider at the top of the sidebar switches to contract mode (everything under `/contracts`), which has its own colour scheme but the same charts and controls. It is a Go port of EVE Contract Radar, and like the rest of Eden Index it only uses public ESI routes (`/contracts/public/...`, `/universe/names`, `/universe/stations`, `/route`). No login and no SSO scopes.

| Page | What it does |
|---|---|
| **Overview** | Contract counts, the **contract price index** (asking price vs Jita value, per region, per market category and over time), the **liquidity index** (% of contract value sellable at Jita within 7 days), median time to liquidate, margin and time-to-liquidate distributions, a risk-vs-reward scatter and the top opportunities. |
| **Opportunities** | Every item exchange and auction valued line by line against the Jita 4-4 order book, either listed (sales tax and broker fee) or dumped into buy orders (sales tax). Shows net profit, margin, time to sell, profit after a one-sigma price move, risk, confidence, score, reason tags and warnings. Filters and CSV export. |
| **Contract page** | Valued item lines with Jita velocity, time to sell, volatility and one-sigma move per line, a liquidation curve, the assessment ("why", tags, warnings), issuer and locations. |
| **Items vs Market** | Single-item contracts grouped by item: cheapest and median unit ask vs Jita, the discount chart, and *contract sales* (contracts that disappeared before expiring). |
| **Time to Liquidate** | Velocity (units and ISK per day), volatility, 30-day trend, time to sell a typical contract quantity and every unit on contracts, days of supply, and liquidity bands for every item type on contracts. |
| **Courier Contracts** | Reward, collateral, volume, high-sec jump count, ISK per jump, ISK per m³ and reward/collateral for every courier contract. |

How contracts are valued and scored:

- **Prices** come from Eden Index's own order books: robust sell (p5) and buy at Jita 4-4, falling back to The Forge. Blueprint copies have no market price and are excluded from the value. Items the issuer *asks for* add to the cost. Thin markets are not trusted: an ask above 1.5× the 30-day traded average is capped, and an item with no Jita trades in 30 days is valued at the best bid (or CCP's average price).
- **Time to liquidate** uses The Forge trade history of the last 30 days. When listed at the best price, the first unit sells to the next buyer (1/V days, where V is units per day), and the rest sell at 20% of daily volume so the price holds. Different item types sell in parallel, so a contract is liquidated when its slowest type (≥2% of value) is. History for every item on contracts is queued automatically after each scan.
- **Risk and score** are ported from Contract Radar: scam keywords, courier collateral and reward ratio, singleton/BPC/abyssal items, unpriced lines and large outlays, plus new checks for low liquidity, volatility, thin markets, "too good to be true" margins and missing history. Score = 35% margin + 25% net profit + 15% confidence + 10% liquidity + 10% time left + 5% watchlist − risk.
- **Contract price index**: a weighted geometric mean of asking price ÷ Jita value over fully priced item exchanges worth at least 1M. Weights are √value. Asks above 4× or below ¼ of the value, and researched blueprints, are left out. 100 = Jita parity. The index is recorded daily per region.

### How prices are computed

- **Order-book snapshots**: every order in every region (`/markets/{region}/orders`) is reduced per item to min sell, max buy, total stock, and a **p5 price**. The p5 price is the volume-weighted average of the best 5% of volume on each side, which is far more robust against single bait orders than the raw min or max. One snapshot is kept per day, so Eden Index builds its own long-term history for all ~19k items.
- **Monthly order-book rollup**: every 6 hours the daily snapshots are averaged per month into a permanent table. Items without fetched trade history still get month-over-month figures, marked ° in the Market Browser, and these monthly numbers outlive the daily-snapshot retention.
- **Trade history**: daily average/high/low/volume from `/markets/{region}/history` (~13 months back). Monthly figures are **volume-weighted averages**.
- **Outlier filtering**: thin markets print absurd trades, such as a ship "sold" for 1% of its value or units dumped into a 100× scam buy order. Days more than 3× away from the volume-weighted median of the surrounding ±15 days are flagged and excluded from averages. About 3% of rows are flagged, but they carry only ~0.15% of traded volume.
- **Eden Index**: for the watchlist basket, the geometric mean of each region's price relative to The Forge, × 100. 100 means Jita parity; 120 means 20% pricier on average.

## Quick start (development)

Requirements: Go 1.26+, Node 20+.

```bash
# 1. Backend: API on :8080 and background ingestion (SQLite file, no setup needed)
cd backend
go run ./cmd

# 2. Frontend dev server on :5173 (proxies /api to :8080)
cd frontend
npm install
npm run dev
```

On first start, the backend loads static data (regions, market groups, item
names: ~2.5 min), then all regional order books (~2 min), then history for the
watchlist (~2 min). Watch progress on the **Data Sources** page.

### Single-binary / production

```bash
cd frontend && npm run build          # outputs frontend/dist
cd ../backend && go build -o eden-index ./cmd
./eden-index                          # serves the API and ../frontend/dist on :8080
```

Or with Docker (see [Deploying publicly](#deploying-publicly) for a public site):

```bash
cp .env.example .env                             # set EDEN_ADMIN_PASSWORD and EDEN_USER_AGENT
docker compose up -d --build                     # SQLite in a volume
docker compose --profile postgres up -d --build  # also starts PostgreSQL (see compose file)
```

### CLI helpers

```bash
go run ./cmd -run static            # run one ingestion job and exit (static|snapshots|history|prices|rollup|contracts|sweep|mer|crossmarket|prediction|vulnerability|zkill)
go run ./cmd -print-schema postgres # print the SQL schema (also in database/schema.sql)
```

## Configuration

All settings are environment variables:

| Variable | Default | Notes |
|---|---|---|
| `EDEN_LISTEN` | `:8080` | HTTP listen address |
| `EDEN_DB_DRIVER` | `sqlite` | `sqlite` or `postgres` |
| `EDEN_DB_DSN` | `eden-index.db` | SQLite file path, or e.g. `postgres://user:pass@host:5432/db?sslmode=disable` |
| `EDEN_FRONTEND_DIR` | `../frontend/dist` | Built frontend to serve (optional) |
| `EDEN_USER_AGENT` | generic | **Please set** to include contact info, as FC (formerly CCP) asks for this |
| `EDEN_ESI_RPS` | `15` | Max ESI requests per second |
| `EDEN_ESI_CONCURRENCY` | `8` | Max in-flight ESI requests |
| `EDEN_SNAPSHOT_INTERVAL` | `1h` | Order-book refresh interval |
| `EDEN_HISTORY_INTERVAL` | `6h` | Watchlist history refresh check (ESI updates history daily ~11:05 UTC) |
| `EDEN_STATIC_INTERVAL` | `168h` | Static data refresh |
| `EDEN_SNAPSHOT_RETAIN_DAYS` | `120` | Days of daily snapshots to keep |
| `EDEN_ALERT_WEBHOOK` | *(empty)* | Discord/Slack-compatible webhook URL that fired price alerts are posted to |
| `EDEN_ADMIN_USER` | `admin` | Admin panel login name |
| `EDEN_ADMIN_PASSWORD` | *(generated)* | Admin panel password. If empty, a random one is generated at each start and printed to the log. Admin features are never open without credentials |
| `EDEN_ADMIN_TOKEN` | *(empty)* | Optional static token for scripts (`X-Admin-Token` or `Authorization: Bearer`) |
| `EDEN_TRUST_PROXY` | | `1` behind a reverse proxy: use `X-Forwarded-For`/`X-Forwarded-Proto` for client IPs, Secure cookies and HSTS |
| `EDEN_RATE_LIMIT` · `EDEN_RATE_BURST` | `10` · `60` | Per-IP API token bucket (requests/s, burst). Expensive endpoints cost more tokens |
| `EDEN_API_CONCURRENCY` | `16` | Max in-flight API requests; the API returns `429` + `Retry-After` when saturated instead of queueing behind the database |
| `EDEN_CORS_ORIGIN` | *(none)* | Extra origin allowed to call `/api` cross-site (the bundled frontend is same-origin and needs none) |
| `EDEN_HISTORY_SWEEP` | `150` | Daily history for the top N most-ordered items per region, behind the regional trade totals (`0` = off) |
| `EDEN_NO_MER` | | `1` = disable the Monthly Economic Report importer |
| `EDEN_MER_BACKFILL` | `12` | Months of regional MER data to import on first run (~70 MB download each) |
| `EDEN_MER_DIR` | `../MER` | Folder of extracted reports, one `YYYYMM/` subfolder each (see [MER/README.md](MER/README.md)); imported before anything is downloaded |
| `EDEN_MER_BASE` | EVE Ref MER mirror | Where `EVEOnline_MER_YYYYMM.zip` files are fetched from (default `https://data.everef.net/ccp/mer`) |
| `EDEN_CONTRACT_REGIONS` | the five hub regions | Comma-separated region ids to scan for public contracts, or `all` |
| `EDEN_CONTRACT_INTERVAL` | `30m` | Contract scan interval (ESI caches public contracts for 30 minutes) |
| `EDEN_CONTRACT_ITEM_BUDGET` | `4000` | Max contract item lists fetched per scan; the first scans of a busy region take a few rounds |
| `EDEN_CONTRACT_ALERT_PROFIT` | `0` (off) | Post new contracts with at least this net profit (ISK, risk < 40) to `EDEN_ALERT_WEBHOOK` |
| `EDEN_NO_CONTRACTS` | | `1` = disable the contract scanner |
| `EDEN_NO_ZKILL` | | `1` = disable public Zkillboard enrichment on the System Threat page |
| `EDEN_ZKILL_BASE` | `https://zkillboard.com/api` | Zkillboard API base URL |
| `EDEN_ZKILL_RPS` | `1` | Max Zkillboard requests per second (please keep this polite) |
| `EDEN_ZKILL_LIMIT` | `300` | Highest-scoring systems refreshed from Zkillboard per daily run (max 1000) |
| `EDEN_NO_INGEST` | | `1` = API only, no background jobs |

## REST API

All endpoints are `GET` and return JSON unless noted. Add `format=csv` to `groups/{id}`, `market`, `types/{id}/compare` and `arbitrage` to get CSV.

| Endpoint | Description |
|---|---|
| `/api/v1/market?region=X&category=Y&month=YYYY-MM` | Items under a market group in a region: price, vs Jita, monthly avg, MoM |
| `/api/v1/groups` · `/api/v1/groups/{id}?region=&month=` | Market tree (flat) · group overview (same as above) |
| `/api/v1/groups/{id}/trend?region=&months=` | Monthly category price level (indexed) and region-vs-Jita ratio |
| `/api/v1/regions` · `/api/v1/months` | Regions with market stats · months with history |
| `/api/v1/types/search?q=` · `/api/v1/types?ids=` · `/api/v1/types/{id}` | Item search · bulk lookup · details |
| `/api/v1/types/{id}/compare` | Item across all regions (queues history fetch) |
| `/api/v1/types/{id}/history?regions=&days=` | Daily trade history (outliers excluded) |
| `/api/v1/types/{id}/monthly?regions=` · `/api/v1/types/{id}/snapshots?regions=&days=` | Monthly aggregates · daily order-book snapshots |
| `/api/v1/prices?types=&regions=` | Current order-book stats matrix (`regions` may include hub station ids) |
| `/api/v1/hubs` | Trade hub stations (Jita 4-4, Amarr VIII, Dodixie, Rens, Hek) |
| `/api/v1/movers?region=&month=` | Monthly gainers / decliners / most traded |
| `/api/v1/heatmap?group=&regions=&max=` | Divergence-from-Jita matrix |
| `/api/v1/arbitrage?from=&to=&mode=instant\|list&tax=&broker=&min_margin=` | Trade opportunities |
| `/api/v1/crossmarket/gap?typeId=&regionId=&hubId=` · `/api/v1/crossmarket/gaps?regionId=&hubId=&minGap=&limit=` | Region-vs-hub sell-book gaps with fees, liquidity/order confidence; live single lookup, stored ranked list |
| `/api/v1/system/vulnerability/{id}` · `/api/v1/system/vulnerability?regionId=&minScore=&tier=&limit=` | Live/30-day vulnerability score for one system with MER and Zkill breakdowns, or the stored leaderboard |
| `/api/v1/prediction/{typeId}/{regionId}` · `/api/v1/predictions?regionId=&minConfidence=&limit=` | 30-day damped-Holt forecast with 80/95% intervals and cross-region gaps; stored top predictions |
| `/api/v1/index?months=` | Eden Index per region (+ monthly series) |
| `POST /api/v1/appraisal {text, location, price_percent, refine_yield}` · `POST /api/v1/appraisal/history {text, location, days, price_percent}` | Value a pasted item list at a hub station or region (with refining/compression and stored forecasts), plus totals at every hub · daily value history for the same basket |
| `/api/v1/regions/trade?period=week\|month\|quarter\|year` | ISK, units and m³ traded per region and in total, money supply and MER trade value |
| `/api/v1/economics/summary` · `/api/v1/economics/series?dataset=&from=&to=&bucket=day\|month&agg=sum\|avg\|last&metrics=&keys=` | Monthly Economic Report datasets (`money_supply`, `mpd`, `mining_band`, `mining_region`, `moon_class`, `moon_region`, `sinks_faucets`, `commodity_faucets`, `indices`, `region_figures`, `kills_daily`, `kills_region`, `kills_ship`) |
| `POST /api/v1/types/resolve {text}` | Resolve a CSV / list of item ids or names to market types (used by watchlist import) |
| `/api/v1/status` | Public data freshness |
| `/api/v1/tracked` | Site basket (read only) |

`/api/v1/index` also takes `types=` (up to 200 ids) to evaluate a custom basket instead of the site basket.

**Admin** endpoints need the session cookie from `POST /api/v1/admin/login {username, password}` or the `EDEN_ADMIN_TOKEN` header: `GET /admin/session`, `POST /admin/logout`, `GET /admin/status`, `GET /admin/logs?q=&limit=`, `POST /admin/jobs/{name}/run`, `POST /tracked {type_id}`, `DELETE /tracked/{id}`, `POST /tracked/import {text, replace}`, and `GET/POST /alerts`, `DELETE /alerts/{id}` (server webhook alerts).
| `/api/v1/contracts/overview?region=&mode=list\|instant&tax=&broker=` | Contract stats, indexes, distributions, risk/reward points, top opportunities |
| `/api/v1/contracts/opportunities?region=&type=&min_profit=&min_margin=&max_ttl=&max_risk=&max_cost=&q=&sort=` | Scored contracts (`format=csv` supported) |
| `/api/v1/contracts/{id}` | One contract with valued lines and liquidation curve |
| `/api/v1/contracts/index?days=` · `/api/v1/contracts/items?region=&q=` · `/api/v1/contracts/liquidity?region=` | Daily index series · items vs market · time to liquidate |
| `/api/v1/contracts/config` | Scanner settings and job state |

## Project layout

```
backend/
  cmd/main.go                 entry point (server + CLI flags)
  internal/config/            env configuration
  internal/ingestion/         ESI client, rate limiter, ingestion jobs, scheduler, history queue
  internal/service/           database layer (SQLite/Postgres) and analysis algorithms
                              (contracts.go + contract_analysis.go: contract storage, valuation, scoring, indexes)
  internal/api/               REST handlers, middleware, static frontend serving
frontend/src/
  pages/                      Dashboard, MarketBrowser, Item, Compare, Heatmap, Trade, CrossMarket,
                               Vulnerability, Prediction, Regions, Region, Economics, Watchlist, Alerts,
                               Appraisal, Status, Admin, About
  local.js                    browser-only watchlist and price alerts (localStorage)
  pages/contracts/            contract mode: Overview, Opportunities, Detail, Items, Liquidity, Couriers
  components/                 Layout, search, tables, selectors, chart helpers
database/schema.sql           PostgreSQL schema (auto-applied on startup)
```

## Tests

```bash
cd backend
go test ./...
cd ../frontend
npm test       # pure-JS helpers (format, stats) via node --test, no extra deps
npm run lint
# optionally against PostgreSQL (drops Eden Index tables in that database!):
EDEN_TEST_PG_DSN="postgres://eden:eden@localhost:5432/eden_test?sslmode=disable" go test ./internal/service/
```

## Notes & limitations

- **PLEX** trades on CCP's global PLEX market (ESI region `19000001`), not on regional order books. Eden Index now seeds that market as a region, tracks PLEX as an item, and values it through the normal item, history, forecast and appraisal endpoints. The Regions tab reports a Non-PLEX trade total so the global PLEX book does not distort regional comparisons.
- Only **public** data is used. Orders inside private citadels are not visible to ESI's public endpoints.
- Region-wide comparisons aggregate all stations in a region. The five empire hub stations are additionally tracked at station level.
- **Contracts**: only public contracts are visible without login (no character, corporation or alliance-only contracts). Courier routes to or from player structures cannot be resolved, and auctions are valued at their buyout, or at the starting bid when there is none (current bids need no login but are not fetched yet).

## Deploying publicly

1. `cp .env.example .env` and set at least `EDEN_ADMIN_PASSWORD` (long and random) and `EDEN_USER_AGENT` (your contact info).
2. Put a TLS-terminating reverse proxy in front. For example, with Caddy:
   ```
   eden.example.com {
       reverse_proxy 127.0.0.1:8080
   }
   ```
   Then set `EDEN_BIND=127.0.0.1` and `EDEN_TRUST_PROXY=1` in `.env`. The app is then only reachable through the proxy and sees real client IPs.
3. `docker compose up -d --build`. The container runs as a non-root user with a read-only root filesystem, no Linux capabilities, a memory limit and a health check.
4. Sign in at `https://eden.example.com/admin`.
5. Back up the `eden-data` volume (SQLite) or the Postgres volume.

See [docs/SECURITY-REVIEW.md](docs/SECURITY-REVIEW.md) for the threat assessment and [SECURITY.md](SECURITY.md) for how to report vulnerabilities.

## Privacy

Visitors have no accounts. Watchlists, price alerts, appraisal text, dashboard layouts and menu selections are stored in the visitor's own browser (localStorage) and never sent to the server. The server logs request paths, status codes and client IPs for slow or failed API calls, and uses client IPs for rate limiting.

## License & credits

Eden Index is free, open source software under the [MIT License](LICENSE). Vibecoded by [Larrett G Yassavi](https://evewho.com/character/2112358875) using various AI software and tools.

EVE Online and all related names, logos and materials are trademarks and intellectual property of Fenris Creations (FC) and of CCP hf. (CCP Games, originally Crowd Control Productions), as the company was known before it became Fenris Creations. Eden Index is not affiliated with or endorsed by Fenris Creations or CCP.
