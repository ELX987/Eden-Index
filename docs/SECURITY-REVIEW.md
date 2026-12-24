# Eden Index security review

*Reviewed 2026-10-18 before the first public deployment; refreshed 2026-12-24
for Industry Intelligence completion (sourcing/forecast/contract BPC value),
Combat & Battle Intelligence imports, automatic daily zKillboard R2Z2 archive
ingestion, the four-database split (market/contracts/industry/combat) with the
`splitdb` migration tool, SDE solar-system data and CI/dependency changes.*

Eden Index is a read-mostly public website. It has no visitor accounts, no
payments and no private EVE data. Only public Fenris Creations (FC, formerly
CCP) data, community mirrors (EVE Ref), public Zkillboard aggregates and the
operator's own ingestion metadata are involved. The assets worth protecting
are:

1. **Availability.** The site stays up and responsive.
2. **Provider reputation.** FC/ESI, EVE Ref, Zkillboard and MER mirrors can
   rate-limit or block an IP or User-Agent that misbehaves.
3. **The admin panel.** It controls ingestion jobs, the site basket and server
   logs.
4. **Data integrity.** Visitors must not be able to change shared data (basket,
   alerts) or poison the numbers.
5. **The host.** The container, its database volume and the machine it runs on.

Likelihood is rated for an ordinary public hobby site: frequent opportunistic
bots and scanners, occasional curious players, and rarely a determined
attacker.

## Findings and fixes

| # | Threat | Before this review | Fix / current state | Residual likelihood / impact |
|---|---|---|---|---|
| 1 | **Unauthenticated admin actions.** Anyone could trigger jobs, edit the watchlist and basket, and create or delete alerts. | **Critical.** With no `EDEN_ADMIN_TOKEN` set (the default) every mutating endpoint was open. | Admin is **fail-closed**. Username/password login issues an HttpOnly, SameSite=Strict, Secure-behind-TLS session cookie (12 h, in memory). If no password is configured, a random one is generated and printed to the log. All mutating/admin endpoints and job triggers (including `sde`, `mer`, `industry`) need a session or token. | Low / High |
| 2 | **Password brute force** on `/admin/login` | n/a | 5 failures per IP trigger a 15-minute lockout, plus a 400 ms delay per failure. Login costs 10 rate-limit tokens. Comparisons are constant-time over SHA-256 digests. Attempts are logged with client IP and truncated username. | Low / High. Use a long random password. |
| 3 | **CSRF** against a signed-in admin | n/a | SameSite=Strict cookie. State-changing cookie requests must also pass an `Origin` / `Sec-Fetch-Site` same-origin check. CORS is off by default and never allows credentials. | Very low / Medium |
| 4 | **Request floods / scraping (DoS)** | Medium. No rate limiting and no server read/idle timeouts (slowloris). | Per-IP token bucket (default 10 req/s, burst 60) plus an in-flight API concurrency cap (default 16; `429` + `Retry-After` when saturated). Expensive endpoints (appraisal 5, industry sourcing/compute POSTs 3–5, combat battle import POST 10, battle revalue POST 5, exports 3, combat overview 2, others 1) cost more tokens. Server read, write and idle timeouts are set, plus a 64 KB header cap. Bodies are size-limited (industry POST bodies 16 KB). | Medium / Medium. A distributed flood still needs an upstream CDN/WAF for real protection. |
| 5 | **Memory exhaustion via cache keys.** Query parameters create cache entries. | Medium. Unbounded response cache. | The cache is capped at 256 entries (oldest evicted). Large economics series are never cached and are capped at 60k rows. Rate-limiter buckets are swept after 10 min idle. The session map is capped. Industry POST cost/tree cache keys hash the request body; GET history/forecast/BPC keys use bounded parameters/model inputs (history/forecast also include query overrides) with 2–5 min TTLs, all within the 256-entry cap. The container has a 2 GB memory limit. | Low / Medium |
| 6 | **Burning the ESI error budget.** Arbitrary `regions=` on `/types/{id}/history` queued fetches for regions where the item does not trade, causing ESI 404/400 errors and risking an ESI ban. | **High.** | Requested regions are filtered to those where the item actually trades. The on-demand history queue is capped at 20,000 pending fetches. Unknown type ids never reach ESI once static data is loaded. Industry history/forecast use stored snapshots rather than live ESI calls; the `industry` job refreshes `/industry/systems/` once daily. | Low / High |
| 7 | **Information disclosure** on the public status page (ESI internals, error messages with URLs, run logs) | Medium | `/status` is now a freshness summary only. Errors, run messages, ESI stats, resource usage, config and logs moved to the admin-only `/admin/status` and `/admin/logs`. Internal errors return a generic `internal error`. | Low / Low |
| 8 | **XSS** | Low. React escapes output; item descriptions are rendered as text after tag stripping. | A strict CSP on the SPA (`script-src 'self'`, no inline script, images only from self and `images.evetech.net`, `frame-ancestors 'none'`). `default-src 'none'` on API responses. Plus `nosniff`, `X-Frame-Options: DENY` and Referrer-Policy. | Very low / Medium |
| 9 | **Clickjacking** | Medium | `frame-ancestors 'none'` and `X-Frame-Options: DENY`. | Very low |
| 10 | **SQL injection** | Low. All queries use bound parameters; dynamic SQL only builds `?` placeholder lists. | No change needed. New industry/POST/queue queries follow the same pattern; table names are never user input. | Very low / High |
| 11 | **Path traversal** in static file serving | Low. Paths are cleaned and joined under the frontend dir. | No change needed. `EDEN_SDE_DIR`/`EDEN_MER_DIR` are operator configuration, not visitor input. | Very low |
| 12 | **Log injection** via the login username | n/a | Usernames are truncated and control characters replaced before logging. | Very low |
| 13 | **Malicious or huge MER download** (mirror compromise or a wrong `EDEN_MER_BASE`) | n/a | HTTPS to the EVE Ref mirror by default (legacy FC CDN still supported), a 400 MB download cap, a temp file in tmpfs (512 MB), streaming CSV parsing with typed columns, and zip entries read in memory without executing or writing outside the database. Local `EDEN_MER_DIR` is operator-controlled. | Very low / Low |
| 14 | **Container escape / host damage** | Medium. The container ran as non-root, but with a writable root FS and default capabilities. | `read_only: true`, `cap_drop: ALL`, `no-new-privileges`, PID and memory limits, a fixed non-root UID, a Docker healthcheck against `/healthz` that rejects non-2xx, and a Postgres port never published. Compose passes all app settings explicitly and the DB uses a healthcheck with `depends_on: condition: service_healthy` (optional when the profile is off). | Very low / High |
| 15 | **Secrets in git** | Medium. `.gitignore` missed `backend/*.old.exe` and `.env.*`. | `.gitignore` covers databases and WAL/SHM/journal sidecars, logs, binaries/`.exe`, `.env*` (except `.env.example`), keys, MER archives, SDE caches and build output. The admin password is only passed by environment. Verified `git ls-files` tracks no DBs, binaries, logs, MER data or `.env` files. | Low / High |
| 16 | **Visitor privacy** | Server-stored watchlist and alerts were shared by everyone and readable by all. | Watchlist, alerts, appraisal history and menu/theme preferences are in the browser's localStorage; the server stores no visitor accounts or profiles. Browser operations still send item ids/quantities, appraisal text, contract filters and watchlist ids to the public API to compute responses; those request bodies are not persisted as visitor data. `/alerts` (legacy server alerts) is admin-only. Access logs record method/URI/status/duration for slow or failed API calls without client IPs (see #20 for query strings). | Low / Low |
| 17 | **Dependency vulnerabilities** | Unknown | Dependabot covers Go, npm, Docker and Actions. CI pins Go 1.26.9 and Node 24, runs `go vet`, `go test`, `govulncheck ./...`, `npm ci`, `npm audit --omit=dev --audit-level=high`, lint, tests, build, schema drift check and Compose config validation. Rebuild images with `--pull` regularly. | Medium / Variable. Keep base images and dependencies patched. |
| 18 | **Spoofed client IPs** to dodge rate limits | n/a | `X-Forwarded-For` is ignored unless `EDEN_TRUST_PROXY=1`, and then the right-most hop is used; `X-Real-IP` is also honored only behind a trusted proxy. | Low. Only enable behind a proxy you control. |
| 19 | **Malicious/corrupt SDE import** (`EDEN_SDE_URL`, `EDEN_SDE_DIR`, local ZIP/dir) | New feature | Source is operator-controlled (default HTTPS EVE Ref mirror); download is capped at 512 MB; JSONL parsing streams entries and starts only after a static-data dependency; `sde` job is admin-triggered/scheduled and writes only to the recipe tables inside a transaction. A local ZIP/dir is trusted operator input. **Residual:** individual decompressed ZIP entries have no separate byte cap, so a malicious archive from an untrusted configured mirror could expand large before/while parsing; use trusted mirrors and keep the job admin-only. | Low / Medium |
| 20 | **Sensitive data in logs/query strings** | Existing residual | Access logging is limited to slow (>500 ms) or failed calls, but logs the full request URI (including query strings such as search terms or type lists). No client IP is logged there; admin login logs IP/username. Request bodies (appraisal text, plan inputs) are not logged. `/admin/logs` is admin-only. | Low / Low. Avoid secrets in query strings; redact query values in future logging changes. |
| 21 | **Health endpoint information** | New `/healthz` | `/healthz` (and the legacy `/api/v1/health` alias) run a 2 s database ping and return only `ok`, `database` status and uptime, with HTTP 200 or 503; no error details, credentials or internal topology. Intended for Docker/reverse-proxy probes. | Very low |
| 22 | **Combat import abuse** (SSRF, unbounded fetches, memory/storage exhaustion, provider rate-limit burn) | New public POST `/api/v1/battles/import` | Request bodies are capped at 512 KiB, killmails per job at `EDEN_COMBAT_IMPORT_LIMIT` (default 2000), references are parsed locally and only allowlisted hosts are ever fetched: the configured ESI base with a strict `/killmails/{id}/{hash}` path and the configured Zkillboard base with numeric `killID`/`related` paths. Arbitrary URLs are rejected with a job error and never dialed. Zkillboard resolution is capped (250 lookups/job) and uses the shared `EDEN_ZKILL_RPS` limiter; ESI fetches use the shared throttled `ESIClient` with bounded worker concurrency. Imports run asynchronously with progress/error reporting, sanitize/truncate stored strings, cap raw audit payloads (gzip+base64, 30-day TTL, pruned by the `combat` job) and are rate-limited (10 tokens). Only public unauthenticated ESI routes are used; no secrets or private data. Residual: a determined visitor can queue multiple jobs; pending jobs are bounded per scheduled run and each fails on invalid input. | Low / Medium |
| 23 | **zKillboard archive ingestion** (untrusted downloads, disk/memory exhaustion, provider abuse) | New scheduled `combat-archive` job | Requests use fixed allowlisted hosts (`r2z2.zkillboard.com`, configurable via `EDEN_ZKILL_ARCHIVE_BASE`), dates are validated as `YYYYMMDD`, and no user-supplied URLs are accepted. The parser streams the raw archive with a 200,000 entries/day guard; downloads are capped at 512 MiB (`EDEN_ZKILL_ARCHIVE_MAX_BYTES`), cached local files are written atomically (temp + rename), retries/backoff honor `Retry-After`, and catch-up is bounded (max days per run, 5-year span guard). Requests use the shared descriptive `EDEN_USER_AGENT`; names resolve via public ESI only; no credentials or private data are involved. Archive data is treated as untrusted input and parsed/validated with caps. Residual: cached raw/index files accumulate on disk without automatic pruning, so disk usage is bounded by operator cache management. | Low / Medium |
| 24 | **Database lock contention and failure blast radius** | Single monolithic SQLite/PostgreSQL database | Data is split into four domain databases (market, contracts, industry, combat) with separate handles, replicated reference tables and no cross-database SQL joins. Per-domain write isolation reduces SQLite lock contention between long market snapshot work and combat/contract ingestion, and per-domain failure blast radius is smaller (a corrupt or unavailable domain database does not take the whole schema with it). Each domain migrates its own schema; no cross-domain transactions are needed. Backups must cover all four databases and SQLite sidecars. | Low / Medium |

## What remains your responsibility when hosting

- **TLS.** Run behind HTTPS (Caddy, nginx, Traefik or Cloudflare). Session
  cookies are only marked `Secure` when the app sees TLS (directly or via
  `EDEN_TRUST_PROXY`). Without TLS the admin password crosses the network in
  clear text.
- **Volumetric DDoS.** A single small server cannot absorb a large flood. Put
  the site behind a CDN with DDoS protection if it becomes popular or a target.
- **Strong admin password.** Use 20+ random characters. Restart the container
  to end every admin session. Keep `EDEN_ADMIN_TOKEN` out of shell history and
  logs.
- **Network binding.** Set `EDEN_LISTEN=127.0.0.1:8080` natively or
  `EDEN_BIND=127.0.0.1` in Compose so only the TLS proxy reaches the app; set
  `EDEN_TRUST_PROXY=1` only behind that proxy.
- **Patching.** Rebuild the image regularly (`docker compose build --pull`) to
  pick up Alpine, Go and Node security fixes.
- **Backups.** Back up all four domain databases with the checks in
  [OPERATIONS.md](OPERATIONS.md): checkpoint/verify each SQLite file, copy all
  four files and their sidecars consistently, use `pg_dump` for each PostgreSQL
  database, and test restores. The databases are rebuildable from public data,
  but MER backfill, history, SDE and archive imports take time.
- **Provider etiquette.** Keep `EDEN_USER_AGENT` pointing at a real contact and
  respect ESI, EVE Ref, Zkillboard (API and R2Z2 archive) and MER mirror rate
  limits/terms. Keep the archive cache directory's disk usage in check.

## Overall likelihood of a disruptive security event

With the fixes above and a TLS proxy in front:

- **Most likely:** a bot or scraper hammering the API. The per-IP rate limit
  and caching should absorb it, so the impact is a few seconds of slowness.
  This will happen regularly but mostly unnoticed.
- **Plausible:** a distributed flood large enough to saturate the server's
  bandwidth or CPU. It is unlikely for a niche site, but nothing at the
  application level can fully stop it; a CDN can.
- **Unlikely:** an admin takeover. It needs the password, and brute force is
  throttled to about 20 guesses per hour per IP.
- **Very unlikely:** data tampering, XSS, SQL injection or a host compromise
  via the app. No known path exists after this review.
