# Operations and repository hygiene guide

*Last verified: 2026-12-19.* See the [README](../README.md) for setup and the
[security review](SECURITY-REVIEW.md) for the threat model.

Eden Index is a single Go process that serves the API, the built frontend (when
present) and an in-process ingestion scheduler. There is no Redis or external
queue. By default it uses a SQLite file; PostgreSQL is supported with
`EDEN_DB_DRIVER=postgres`.

## Configuration and process model

- **Native runs read process environment variables only.** The Go binary does
  not load `.env` automatically. Export variables in your shell/service (for
  example `set -a; . ./.env; set +a` in POSIX shells, or set them in the
  service unit/Windows environment) or use Docker Compose, which loads `.env`
  next to `docker-compose.yml`.
- **`EDEN_LISTEN` is the app's HTTP bind address** (default `:8080`). For a
  native public deployment behind Caddy/nginx set
  `EDEN_LISTEN=127.0.0.1:8080` and `EDEN_TRUST_PROXY=1`.
- **`EDEN_BIND` and `EDEN_PORT` are Docker Compose host-port variables only**
  (`${EDEN_BIND:-0.0.0.0}:${EDEN_PORT:-8080}:8080`); the Go binary ignores
  them. The container always listens on `:8080`.
- Run **one writer/scheduler process per SQLite database**. Multiple processes
  writing the same SQLite file will contend and duplicate scheduled work. To
  run a read-only API instance for maintenance, set `EDEN_NO_INGEST=1` and
  point it at a copy, not the live file.
- One-off jobs can be run with `cd backend && go run ./cmd -run <job>` or the
  built binary with `-run <job>`. `-print-schema postgres` prints the
  PostgreSQL schema; `database/schema.sql` must match it (checked in CI).
- Schema migrations run automatically on startup. Back up before upgrading.

### Health and monitoring

| Endpoint | Purpose |
|---|---|
| `GET /healthz` | Readiness: pings the database with a 2 s timeout; returns 200 when the process and database are ready and 503 when the database is unavailable. Docker's healthcheck and load balancers should use this endpoint and treat non-2xx as unhealthy. |
| `GET /api/v1/health` | Legacy API alias for the same readiness handler (also 200/503 with a database ping). |
| `GET /api/v1/status` | Public data-freshness summary: last job runs/successes, row counts, job schedule and Tranquility status. |
| `GET /api/v1/admin/status` · `/api/v1/admin/logs` | Admin-only resource usage, job state, errors and recent server log. |

Docker Compose limits container logs to five 20 MB files per service and uses
`restart: unless-stopped`. The app's access log records the request method,
full request URI (including query strings), status code and duration for slow
(over 500 ms) or failed API calls; it does not log client IPs or request
bodies. Admin login success/failure logs include the client IP and truncated
username. Avoid putting secrets in query strings and keep `/admin/logs` private.

## Scheduled jobs and ownership

All jobs are registered in `backend/internal/ingestion/worker.go`. Except
`static`, jobs wait for the first successful static load before starting.
`EDEN_NO_INGEST=1` disables all scheduled jobs (API only). Failed jobs retry
after 5 minutes when their normal interval is longer. A job already running is
skipped rather than overlapped. Jobs run in-process with the server's context;
stopping the server aborts in-flight jobs (they are marked `aborted` and
retried on the next start).

| Job | Default interval | Disabled by | Depends on / notes |
|---|---|---|---|
| `static` | 168h | — | ESI universe regions, market groups, item types, global prices; gates all other jobs. |
| `snapshots` | 1h | — | ESI regional order books; prunes daily snapshots older than `EDEN_SNAPSHOT_RETAIN_DAYS` (`0` disables pruning), rolling up affected months first; triggers `sweep` after each refresh. |
| `history` | 6h | — | ESI history for tracked basket types in regions where they trade. |
| `prices` | 24h | — | ESI global average/adjusted prices. |
| `rollup` | 6h | — | Rolls daily snapshots into permanent `snapshot_monthly` averages. |
| `sweep` | 24h | `EDEN_HISTORY_SWEEP=0` | Daily history for top-N ordered items per active region; loads missing packaged volumes. |
| `mer` | 12h | `EDEN_NO_MER=1` | Local `EDEN_MER_DIR` folders first, then EVE Ref MER mirror/backfill. |
| `contracts` | 30m | `EDEN_NO_CONTRACTS=1` or `EDEN_CONTRACT_INTERVAL=0` | Public ESI contracts, item lists within budget, Jita valuation, courier routes; prunes gone contracts after 35 days; queues Forge history for contract items. |
| `crossmarket` | 6h | — | Recomputes stored region-vs-hub gaps from snapshots. |
| `prediction` | 6h | — | Recomputes stored 30-day damped-Holt forecasts for active books. |
| `vulnerability` | 24h | — | Recomputes System Threat scores from MER/contracts/solar systems/Zkill. |
| `zkill` | 24h | `EDEN_NO_ZKILL=1` or `EDEN_ZKILL_LIMIT=0` | Polite Zkillboard refresh for the top-scoring systems (default 300, cap 1000). |
| `sde` | 168h | `EDEN_NO_SDE=1` | Downloads/parses the SDE JSONL archive into the recipe graph. |
| `industry` | 24h | — | Refreshes ESI system cost indices, then computes rankings for The Forge with `npc-max` and `engineering-t2`. |
| `combat` | 1h | `EDEN_NO_COMBAT=1` or `EDEN_COMBAT_INTERVAL=0` | Refreshes ESI insurance prices when stale, processes queued battle import jobs (bounded), rebuilds regional combat rollups and baselines, revalues a bounded number of recent battles (`EDEN_COMBAT_REFRESH_DAYS`/`EDEN_COMBAT_REFRESH_LIMIT`), and prunes expired raw combat payloads and finished import jobs older than 7 days. On-demand imports still work when the scheduled job is disabled, using `apiServer.combatProcess`. |

`mer` and `sde` are optional importers; if disabled, existing stored data is
still served. `contracts`, `history`, `sweep`, `prediction` and `crossmarket`
depend on the order-book/history data they read, and `industry` depends on the
`snapshots`/`prices`/`sde` data; check the Data Sources or Admin panel after
first start. On a fresh database, first start loads static data, then order
books/history, and imports SDE/MER as their jobs run. Because `sde` and
`industry` both start after static data on a brand-new database, rankings can
run before the SDE import finishes; if Industry opportunities are empty after
first start, rerun `industry` (Admin or `-run industry`) once `sde` reports
success.

## Backup and restore

### SQLite (default)

SQLite runs in WAL mode. The live database is the main `.db` file **plus** any
`-wal` and `-shm` sidecars; copying only the `.db` while WAL has unwritten
pages loses recent data.

**Preferred backup (app stopped):**

1. Stop the server gracefully (Ctrl+C or `docker compose stop app`) so it
   closes the database. If the process was killed, do not delete the WAL file.
2. With the app stopped, open the database once with SQLite tooling if
   available and checkpoint:
   ```sql
   PRAGMA wal_checkpoint(TRUNCATE);
   PRAGMA integrity_check;
   ```
3. Copy the `.db` file (and any remaining `-wal`/`-shm` sidecars together) to
   a backup location, with restrictive permissions.
4. Verify the backup by opening it read-only and running
   `PRAGMA integrity_check;` (expect `ok`) before relying on it.

**Online backup (app running):** use SQLite's backup API/CLI if installed on
the host, for example `sqlite3 /path/to/eden-index.db ".backup '/backups/eden-$(date +%F).db'"`.
Do not copy a live `.db` file on its own. For Docker named volume `eden-data`,
stop the app and copy the whole volume content (including sidecars) with a
helper container, or run `sqlite3` against the volume path from the host.

**Restore:**

1. Stop the app.
2. Move the current database and any `-wal`/`-shm` files aside (do not mix
   sidecars from different database versions; a stale `-wal` next to a restored
   main file can corrupt or replay the wrong data).
3. Copy the verified backup into place as `EDEN_DB_DSN` (for Compose,
   `/data/eden-index.db`).
4. Start the app, check `GET /healthz` returns 200, then check
   `GET /api/v1/status` for fresh job runs and expected row counts.

Never delete a `-wal` file without first stopping the writer and checkpointing
or confirming a complete backup; WAL contains committed transactions.

### PostgreSQL (`--profile postgres`)

Set `EDEN_DB_DRIVER=postgres` and `EDEN_DB_DSN` in `.env`, then start with
`docker compose --profile postgres up -d --build`. The app waits for the `db`
healthcheck before starting.

```bash
# logical backup while running
docker compose --profile postgres exec -T db \
  pg_dump -U eden -d eden -Fc > eden-$(date +%F).dump

# restore into a clean/dedicated database (stop app writers first)
docker compose --profile postgres exec -T db \
  pg_restore -U eden -d eden --clean --if-exists --no-owner < eden-YYYY-MM-DD.dump
```

For volume snapshots, stop the `db` service first or use `pg_dump` (a raw copy
of a running PostgreSQL data directory is not a consistent backup). Test a
restore on a clean machine/database before major releases. Keep backups
outside the container volume and restrict access (backups can include private
operator data such as alerts/settings; no visitor accounts are stored).

### SQLite maintenance

Run these during a quiet window or after stopping the app (VACUUM rewrites the
whole database and needs free disk roughly equal to its size):

```sql
PRAGMA wal_checkpoint(TRUNCATE);  -- fold WAL back into the main file
PRAGMA optimize;                  -- refresh query planner statistics
PRAGMA integrity_check;           -- verify pages
VACUUM;                           -- reclaim free pages (optional, slow)
```

Monitor `.db`, `-wal` and `-shm` sizes; a very large WAL usually means a
long-running reader/writer or an interrupted process. For PostgreSQL, schedule
`VACUUM (ANALYZE);` or autovacuum monitoring and back up with `pg_dump`.

### Retention and disk use

- **Daily snapshots:** `EDEN_SNAPSHOT_RETAIN_DAYS` (default 120; `0` disables
  pruning) is applied after each `snapshots` run. Before deleting daily rows,
  `PruneSnapshots` rolls up any affected month into `snapshot_monthly`, so
  monthly history survives even if the scheduled `rollup` is behind.
- **Contracts:** gone contracts (and their items/values) are pruned after 35
  days by the contract scanner.
- **Errors:** `ingest_errors` is capped at 2000 rows (pruned after runs).
- **Not currently auto-pruned:** `job_runs`, historical cross-market rows,
  imported MER/MER-derived rows and imported combat battles/killmails. Combat
  raw provider payloads (`combat_raw_payloads`, gzip+base64, default 30-day TTL)
  and finished combat import jobs older than 7 days are pruned by the `combat`
  job. Monitor database growth and prune/archive according to your own
  retention policy; take a backup before manual deletes.
- **Local folders:** MER extracted reports and ZIPs are ignored by git;
  `node_modules`, `frontend/dist`, `data/`, local DBs, logs and old binaries are
  ignored too. See the hygiene checklist below.

## Local artifacts cleanup guidance (do not delete blindly)

At the audit/cleanup pass the workspace contained ignored files that were not
tracked by git:

- `backend/eden-index.db` (~968 MB, active December 19 data) and an older
  `data/eden-index.db` (~512 MB, December 3 data), plus `data/server.log`.
- Old binaries `backend/eden-index`, `backend/eden-index.exe` and
  `backend/eden-index.old.exe`.
- `MER/` with extracted `EVEOnline_MER_YYYYMM/` folders and about 650 MB of
  `EVEOnline_MER_YYYYMM.zip` files, including a duplicate
  `EVEOnline_MER_202609 (1).zip`.
- `frontend/node_modules` and `frontend/dist` (reproducible from package
  lockfiles).

Recommended safe cleanup (inspect first; verify before deleting):

1. **Keep one active database.** Decide which DB is live (usually
   `backend/eden-index.db` when running from `backend/`). Back it up with the
   procedure above; verify `PRAGMA integrity_check`. Only then move the stale
   `data/eden-index.db` and old logs to an archive or remove them. Do not
   delete `-wal`/`-shm` without stopping the writer and checkpointing or
   confirming the backup contains the committed WAL data.
2. **Dedupe MER archives.** The importer reads extracted folders
   (`YYYYMM/` or `EVEOnline_MER_YYYYMM/`), not `.zip` files in `EDEN_MER_DIR`.
   Confirm every month you need exists as an extracted folder and is loaded
   (`mer` job / Data Sources), then archive or remove duplicate ZIPs such as
   `EVEOnline_MER_202609 (1).zip`. Keep at least one copy of any archive you
   want to re-import.
3. **Remove old executables** (`backend/eden-index.old.exe`, unused `.exe`)
   only after stopping them and confirming the current build works.
4. **Reclaim SDE/cache/temp files** if you set `EDEN_SDE_CACHE` inside the
   workspace; default cache lives in the OS temp directory
   (`eden-index-sde-latest.jsonl.zip`). The SDE archive is large and
   re-downloadable; keep one cache copy if downloads are expensive.
5. **Do not commit any of these artifacts.** `.gitignore` covers databases,
   WAL/SHM, logs, `.env*`, `dist`, `node_modules`, MER data, executables and
   SDE cache ZIPs.

## Upgrades, rollback and release checks

1. Back up the database and test restore periodically (at least once per
   release train).
2. Rebuild images with `docker compose build --pull` to pick up base-image
   security fixes.
3. On startup, idempotent schema migrations add new tables/columns. After a
   planned upgrade check `/healthz`, `/api/v1/status`, job runs and the
   Industry/SDE/contract/economics/combat pages. Combat imports are user-triggered;
the first battle appears after an import is queued and its job reaches
`completed`. Batches of killmail fetches are bounded by `EDEN_COMBAT_IMPORT_LIMIT`
and share the ESI/Zkillboard rate limits.
4. Rollback: stop the app, restore the pre-upgrade backup, and run the previous
   image/binary. Keep the old database until the new version has been verified.
5. Before a release verify:
   - `go vet ./...`, `go test ./...`, `govulncheck ./...`;
   - `npm ci`, `npm run lint`, `npm test`, `npm run build`,
     `npm audit --omit=dev --audit-level=high`;
   - schema drift check (`go -C backend run ./cmd -print-schema postgres` matches
     `database/schema.sql`);
   - Docker build and `docker compose config` (default and
     `--profile postgres`);
   - updated `docs/SECURITY-REVIEW.md`, methodology docs,
     `THIRD_PARTY_NOTICES.md` and release notes;
   - backup/restore drill signed off and rollback plan recorded.

## Security operations checklist

- Use TLS behind a controlled reverse proxy for any non-loopback deployment.
  Set `EDEN_TRUST_PROXY=1` only when the proxy overwrites `X-Forwarded-*`; set
  `EDEN_LISTEN=127.0.0.1:8080` natively or `EDEN_BIND=127.0.0.1` in Compose.
- Use a long random `EDEN_ADMIN_PASSWORD` (or a strong `EDEN_ADMIN_TOKEN` for
  scripts); leave the admin panel fail-closed. Restart the server to end all
  admin sessions.
- Keep `EDEN_USER_AGENT` pointed at a real contact; respect ESI, EVE Ref,
  Zkillboard and MER mirror terms and rate limits.
- Keep dependency updates current (Dependabot, CI audits, `govulncheck`) and
  re-check `THIRD_PARTY_NOTICES.md` per release.
- Review logs for secrets/query data; do not paste admin logs publicly.

## Ownership and cadence

| Cadence | Activities |
|---|---|
| Weekly | Triage new issues and job failures; check Data Sources/Admin freshness and error counts; review Dependabot updates; keep provider budgets polite. |
| Per release | Run the release checks above; review security-review delta, changelog/roadmap, methodology and attribution changes; backup/restore drill; accessibility spot check. |
| Monthly | Review database size/retention and slow queries; verify backups restore; review dependency updates and provider/source terms and last-verified dates. |
| Quarterly / after game changes | Re-validate industry formulas against the current SDE/game mechanics, source coverage and regional/system-threat assumptions; update methodology versions and docs. |

Domain ownership is listed in `.github/CODEOWNERS` (backend/api,
backend/ingestion, backend/service, frontend, docs). Formula changes require a
methodology doc update, tests/golden checks and review by the owning domain.
