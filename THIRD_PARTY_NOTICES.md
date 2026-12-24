# Third-party notices and attributions

*Last verified: 2026-12-24.* This file covers the external data sources, upstream
projects and dependencies used by Eden Index. Eden Index itself is released under
the [MIT License](LICENSE).

## EVE Online and Fenris Creations / CCP

EVE Online, the EVE logo, EVE and all associated logos and designs are the
intellectual property of Fenris Creations (FC, formerly CCP hf. / CCP Games,
originally Crowd Control Productions). All artwork, screenshots, characters,
vehicles, storylines, world facts and other recognizable features of that
intellectual property, and all game data shown by Eden Index, belong to their
respective owners, FC and CCP hf. EVE Online and the EVE logo are registered
trademarks of their owner. All rights reserved worldwide. All other trademarks
are the property of their respective owners.

Eden Index is an independent fan project. It is not affiliated with, sponsored
or endorsed by Fenris Creations or CCP, and neither is responsible for its
content, functioning or any damage arising from its use.

Game data is used under the EVE Developer License Agreement for
non-commercial, non-profit fan use. Re-check the current agreement before
adding donations, advertising, paid tiers or other commercial use.

## EVE Swagger Interface (ESI)

Market orders, daily market history, public contracts, public routes, universe
names/types/stations, global average/adjusted prices, server status, public
killmails (via provider-supplied id and hash), public insurance prices and
industry system cost indices come from the public EVE Swagger Interface:

- <https://developers.eveonline.com/>
- <https://esi.evetech.net/>

Only unauthenticated public routes are used. No EVE SSO login, scopes, character
or corporation data is requested. Eden Index identifies itself with
`EDEN_USER_AGENT`; public operators should include real contact details.

Item and character images are loaded from Fenris Creations' image server
(`images.evetech.net`).

## EVE Ref mirrors: SDE and Monthly Economic Report

EVE Ref publishes community mirrors of CCP/Fenris Creations data at
<https://data.everef.net/>. Eden Index defaults to these mirrors:

- **Static Data Export (SDE)** JSONL archive:
  `https://data.everef.net/ccp/sde/eve-online-static-data-latest-jsonl.zip`
  (configurable with `EDEN_SDE_URL`; a local ZIP or extracted directory can be
  used with `EDEN_SDE_DIR`). The archive contains the blueprints, types, groups
  and categories used by Industry Intelligence.
- **Monthly Economic Report (MER)** archives:
  `https://data.everef.net/ccp/mer/` via each year's `index.json`
  (configurable with `EDEN_MER_BASE`). The older CCP CDN layout remains
  supported as a fallback.

EVE Ref is an independent fan project and is not affiliated with or endorsed by
Fenris Creations or CCP. Thank you to EVE Ref and its contributors for keeping
these mirrors available. Please respect their bandwidth and terms; set
`EDEN_MER_BASE` or `EDEN_SDE_URL` to your own mirror if appropriate.

## Zkillboard

Zkillboard enrichment reads the public Zkillboard statistics API and, for
Combat & Battle Intelligence imports, resolves user-supplied zKillboard kill and
related references to ESI killmail ids/hashes. Combat archive ingestion uses
the public R2Z2 archive endpoints documented at
<https://zkillboard.com/api/docs/#archives>
(`r2z2.zkillboard.com/history/totals.json`, `/history/{date}.json` and
`/history/raw/{date}.json`), cached for one day per the provider documentation,
with a polite descriptive User-Agent, no excessive 404 polling and respect for
`Retry-After`. Zkillboard and archive data is community killboard data, not
official CCP/Fenris Creations data, and its estimates are approximations. Eden
Index is not affiliated with or endorsed by Zkillboard. Please keep requests
polite and respect Zkillboard's terms; the shared `EDEN_ZKILL_RPS=1` limit
applies to the API-based features.

## EVE Contract Radar

Contract mode is an original Go reimplementation inspired by the ideas and
risk/opportunity scoring approach of **EVE Contract Radar**. Credit goes to the
EVE Contract Radar project and its authors for the contract-mode concepts and
scoring model.

This repository does not vendor upstream EVE Contract Radar source files and
does not include a copy of its license. Before redistributing any code derived
from upstream, verify the upstream project's current license and include its
required attribution and license text here.

## Open-source dependencies

Eden Index bundles or depends on open-source software. License texts for
transitive dependencies are available from the respective packages in
`backend/go.mod` / `backend/go.sum` and `frontend/package.json` /
`frontend/package-lock.json`:

- Backend: `github.com/jackc/pgx/v5` (MIT), `modernc.org/sqlite` (BSD-3-Clause)
  and their transitive dependencies, plus the Go standard library.
- Frontend: React, React DOM, React Router, Recharts, Vite, `@vitejs/plugin-react`
  and oxlint, mostly MIT-licensed, plus their transitive dependencies.

Container base images (`node:24-alpine`, `golang:1.26-alpine`, `alpine`) and
`postgres:17-alpine` are distributed under their respective upstream licenses.
Review and rebuild them regularly for security updates.

## Attribution in other places

- [README.md](README.md) credits the data providers and links to this file.
- The in-app **About** page lists the main public sources and links to this
  notice in the repository footer.
- The **Data Sources** page and the Admin panel show job freshness and source
  status.
