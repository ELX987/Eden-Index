# Eden Index Project Roadmap

## 🌟 Overview
Eden Index is designed to be a comprehensive market analysis web application for EVE Online, built with Go. Its primary function is to ingest publicly available data from the ESI, analyze historical cost fluctuations (monthly basis), and generate detailed regional comparisons for item categories, subcategories, and individual assets across every region ingame, even places like nullsec, Pochven, and Zarzakh.

## 💻 Blueprint
### Backend
*   **Language:** Go (Golang)
*   **Responsibilities:**
    *   API Gateway: Serve data to the frontend via RESTful endpoints.
    *   Data Ingestion Engine: Orchestrate calls to external ESI APIs, handle rate limiting, and manage historical data collection jobs.
    *   Database Layer: Interact with the persistent data store.
    *   Analysis Service: Perform complex time-series analysis (monthly comparisons, delta calculations) on stored raw data.
*   **Dependencies/Key Libraries:**
    *   `net/http`, `encoding/json`: Core HTTP handling and JSON serialization/deserialization.
    *   A robust HTTP client with request throttling/backoff logic (e.g., using custom middleware or a library wrapper).
    *   Database Driver (e.g., PostgreSQL driver: `github.com/lib/pq`).
    *   Scheduling/Job Queue mechanism (e.g., Redis + Go worker patterns for handling delayed data pulls).

### Frontend
*   **Technology:** React (Recommended) or Vue.js. (Chosen for component-based architecture and ecosystem maturity).
*   **Responsibilities:**
    *   Visualization: Display complex market trends using interactive charting libraries.
    *   Filtering/Input: Allow users to select date ranges, regions, item types, etc.
    *   Dashboard Assembly: Present the final analysis in an intuitive dashboard format.
*   **Dependencies:**
    *   React/Vue framework structure.
    *   Charting library (e.g., Chart.js, D3.js wrappers).

### File Structure & Dependencies
```
/eden-index
├── backend/
│   ├── cmd/           // Main entry point for the API server
│   ├── internal/
│   │   ├── api/       # HTTP handlers and routing logic
│   │   ├── ingestion/ # ESI data fetching and processing workers
│   │   └── service/   # Business logic (e.g., analysis algorithms)
│   └── go.mod         # Go module definition
├── frontend/
│   ├── src/           # Source code for the web app
│   │   ├── components/ # Reusable UI elements
│   │   ├── pages/      # Top-level view components (Dashboard, Config)
│   │   └── App.js
│   ├── package.json   # Node dependencies
│   └── ...
├── database/
│   └── schema.sql     # Initial database setup script
└── README.md          // Project overview
```

## ✨ Ideal Feature List
1.  **Core Market Dashboard (MVP)**: Display cost differences (Current vs. Last Month) for selected item categories per region.
2.  **Deep Dive Analysis**: Drill-down capability from Category $\rightarrow$ Subcategory $\rightarrow$ Individual Item, showing historical price charts over time.
3.  **Regional Comparison View**: Side-by-side comparison chart comparing the same asset in multiple regions (e.g., Is item X cheaper in Sov vs. Nullsec?).
4.  **Data Source Monitoring**: A dashboard view showing the last successful data pull date and any ingestion failures/warnings.
5.  **API Endpoints**: Secure RESTful endpoints to query processed analysis data (`GET /api/v1/market?region=X&category=Y&month=Z`).

## 🗺️ Implementation Roadmap & Timeline Estimate

### Phase 0: Setup & Data Scoping (Est: 2 Weeks)
*   **Goal**: Establish basic architecture and confirm initial data sources.
*   **Tasks**:
    1.  Set up Go backend boilerplate and PostgreSQL connection.
    2.  Build basic frontend scaffolding (React setup).
    3.  Identify **all required ESI endpoints**.
    4.  Implement basic rate-limiting and error handling for API calls in Go.

### Phase 1: Core Data Ingestion & MVP Dashboard (Est: 6 Weeks)
*   **Goal**: Successfully pull enough data to show *some* comparison chart.
*   **Tasks**:
    1.  Develop the ESI ingestion worker (Go). Target initial, low-risk endpoints first (e.g., basic item price listing for a small set of items/regions).
    2.  Implement monthly aggregation logic in the backend service layer.
    3.  Build the MVP Dashboard frontend to consume mock/limited data and display simple charts (Category comparison only).

### Phase 2: Full Coverage & Analysis Depth (Est: 8+ Weeks)
*   **Goal**: Achieve full scope, including all regions and deep item-level analysis.
*   **Tasks**:
    1.  Integrate fetching for complex/high-volume data sources (e.g., commodity price feeds).
    2.  Refine the time-series analysis algorithms to handle missing data points robustly.
    3.  Develop advanced visualization components in React (side-by-side comparisons, heatmaps of pricing divergence).

## ⏱️ Data Pulling Estimate & Permissions
*   **Required Data Scope**: Item prices over multiple months for specific regions across item taxonomies.
*   **Publicly Accessible ESI Endpoints**: The majority of market data should be available via public endpoints like `scifi-api/v1/...` or commodity/market price feeds, which typically do not require character credentials. We must focus on endpoints that query global marketplace data rather than player inventory lookups.
*   **Permissions Requiring Login (High Risk)**: Any endpoint requiring a specific user's UUID (`character/characters/{uuid}`) for personal status or transaction history **MUST BE AVOIDED**. For the scope requested, we should stick to public market feeds which generally only need API key authentication if rate limits are hit, not character credentials.
*   **Time Estimation**: The time estimate is heavily dependent on ESI rate limits and data complexity. Pulling *all* necessary historical data for every region across all time requires a significant, continuous background process (the worker service). Initial MVP scope can be achieved within 2-3 months of dedicated engineering effort once the architecture is stable.

---

## ✅ Implementation Status (updated 2026-10-12)

All four phases of the original plan are implemented. See `README.md` for usage.

**Corrections to the original plan:** the ESI market endpoints are `esi.evetech.net/markets/...` (there is no `scifi-api`); none of them need an API key or login. Redis turned out to be unnecessary: scheduling and the on-demand history queue run in-process. SQLite is the zero-config default and PostgreSQL is supported through the same code path.

| Area | Status |
|---|---|
| Phase 0: Go boilerplate, DB connection, React scaffolding, ESI endpoint list, rate limiting | ✅ Done. Token-bucket limiter, error-limit and `X-Ratelimit-*` handling, 420/429/5xx retries with backoff |
| Phase 1: ESI ingestion worker | ✅ Static data (regions, 2.1k market groups, ~20k items), all regional order books hourly, daily history for watchlist items + on-demand history queue |
| Phase 1: Monthly aggregation | ✅ Volume-weighted monthly averages, MoM deltas, outlier-robust (volume-weighted rolling median filter) |
| Phase 1: MVP dashboard | ✅ Dashboard with Eden Index, trends, movers, hub board |
| Phase 2: All regions incl. nullsec, Pochven, Zarzakh | ✅ Every region with a market (~60 live) is classified by space type |
| Phase 2: Robust handling of missing data | ✅ p5 order-book prices, outlier flags, nulls handled throughout |
| Phase 2: Advanced visualisations | ✅ Side-by-side regional comparison, divergence heatmap, multi-region history |
| Feature 1: Core market dashboard | ✅ |
| Feature 2: Deep dive Category → Subcategory → Item | ✅ Market Browser + Item page |
| Feature 3: Regional comparison view | ✅ Compare page + per-item regional table |
| Feature 4: Data source monitoring | ✅ Data Sources page (`/api/v1/status`) |
| Feature 5: REST API (`/api/v1/market?region=&category=&month=`) | ✅ Plus ~25 more endpoints, CSV export, admin-token-protected mutations |
| Feature 6: Cross-market gap finder | ✅ `/crossmarket/gap` and `/crossmarket/gaps` with liquidity/order confidence; scheduled every 6h |
| Feature 7: System vulnerability scoring | ✅ `/system/vulnerability/{id}` and leaderboard from 30 days of battles, contracts and region figures; scheduled daily |
| Feature 8: Predictive market depth | ✅ Damped-Holt 30-day forecasts with 80/95% intervals; `/prediction/{typeId}/{regionId}` and `/predictions`; scheduled every 6h |
| Extras | ✅ Eden Index (regional cost-of-goods index), trade route / arbitrage finder, region pages, watchlist, Docker image + compose, unit tests (SQLite + Postgres), typed API errors, concurrency/429 limiting, config validation |

### Ideas for next steps
- ~~Station-level hub pricing~~ ✅ done: hub tables on item pages, hub board, hub-to-hub trade routes.
- ~~Jump-distance aware trade routes~~ ✅ hub-to-hub jump counts + profit per jump (region-to-region still TODO).
- ~~Volatility metrics & alerting~~ ✅ 30-day volatility/trend per region; price alerts with webhook delivery.
- ~~Seasonality analysis~~ ✅ day-of-week price/volume pattern on item pages.
- Manufacturing margin view (needs blueprint data from the SDE).

### Update 2026-11-29: Analysis pass (report follow-up)
The three roadmap features from the code review are now implemented end to end, with the hardening items that could be done safely without a risky refactor:

- **Cross-market gap finder** (`/cross-market/gap`, `/cross-market/gaps`): live region-vs-hub sell-book comparison with fees, liquidity/order confidence, storage of the best gaps and a 6-hour ingestion job. The report's table, API, ingestion hook and scoring model are all present.
- **System vulnerability scoring** (`/system/vulnerability/{id}`, `/system/vulnerability`): 0-100 weighted score (military 35%, economic 30%, political 20%, security 15%) from MER battles, active contract activity and regional production/destruction/bounty data; static solar-system geometry and security imported from the MER CSVs; daily ingestion job; constellation map and component breakdown in the UI.
- **Predictive market depth** (`/prediction/{typeId}/{regionId}`, `/predictions`): damped Holt linear trend on log prices with 80/95% intervals, predicted sell/buy prices and a confidence score; every 6-hour job forecasts the active order books.
- **Hardening**: typed service errors mapped to 400/404 (instead of every failure being a 500), config validation at startup, an in-flight concurrency cap with `429` + `Retry-After`, context-aware prediction/gap calls, and idempotent upserts for the new analysis tables.
- **Tests**: backend unit/integration tests for all three features plus config validation; frontend pure-helper tests; full `go test`, `go vet`, `npm test`, `npm run lint`, `npm run build` clean.

### Update 2026-10-13
- **Appraisal tool** (`/appraisal`, `POST /api/v1/appraisal`): values pasted inventory, contract, EFT and multibuy text at any hub or region, with totals at all five hubs.
- **Item page**: click-to-copy prices, 7-day moving-average overlay, day-of-week seasonality card. Recently viewed items appear in the search box.
- **UX**: toasts, a filter box on large tables, an offline banner, an error boundary (a crashing page no longer blanks the app), a skip link, focus rings, a mobile nav backdrop, and alert thresholds that accept `700m` / `1.5b`.
- **Fixes**: Market Browser crashed on navigation from the root (stale `items: null`). Unknown item ids waited 5s on ESI and could trigger ESI calls. Created alerts that fired immediately never reached the webhook. NaN/Inf query params broke responses. Byte truncation split UTF-8 characters. Some scan loops never checked `rows.Err()`. Migrations shared the 10s ping timeout. Search results could arrive out of order.
- **Performance**: `/index` and `/months` are cached (invalidated on watchlist changes); `/index` dropped from ~450ms to <1ms when warm. API tests went from 16s to <1s.
- **Cleanup**: removed leftover Vite boilerplate (App.jsx, App.css, assets, icons.svg) and the duplicate geometric-mean code. Lint is clean.
- **Next ideas**: region-to-region jump counts (needs a representative system per region), manufacturing margins (SDE blueprints), and a light theme.
- ~~Long-term archive~~ ✅ daily snapshots roll into a permanent `snapshot_monthly` table (and trade-history days dropped by ESI are kept, never deleted).

### Update 2026-10-14: Contract mode (EVE Contract Radar, ported to Go)
- **Markets ⇄ Contracts slider**: contract mode lives under `/contracts`, with its own indigo/cyan/magenta palette over the same components and charts.
- **Port of EVE Contract Radar** (Python/FastAPI → Go): public contract polling per region, item fetching, valuation, risk scoring, opportunity scoring (same weights), reason tags, the "why" text, opportunity webhook alerts and CSV export. SSO character contracts and structure markets were dropped (they need login). External price sources (Adam4Eve, Fuzzwork, Janice…) are replaced by Eden Index's own Jita order books.
- **New contract indexes**: contract price index (asks vs Jita value) per region, per category and daily over time; liquidity index; contract sales per item (contracts gone before expiry).
- **Profitability vs market**: list or instant-sell modes with tax/broker settings, profit after a one-sigma adverse move, thin-market caps, BPC and requested-item handling.
- **Time to liquidate**: Jita velocity and volatility per item, a time-to-sell model, liquidation curves, liquidity bands, days of supply. The Forge history for contract items is queued automatically.
- **Courier routes**: high-sec jump counts via `/route`, ISK per jump (a TODO in the Python version).
- **Next ideas**: auction bids (`/contracts/public/bids`, no login needed), issuer reputation from contract history, haul-aware valuation for contracts outside The Forge, contract price history charts per item.
