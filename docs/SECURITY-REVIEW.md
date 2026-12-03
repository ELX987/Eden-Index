# Eden Index security review

*Reviewed 2026-10-18, before the first public deployment.*

Eden Index is a read-mostly public website. It has no visitor accounts, no
payments and no private EVE data. Only public Fenris Creations (FC, formerly CCP) data is involved. The assets
worth protecting are:

1. **Availability.** The site stays up and responsive.
2. **The server's ESI reputation.** FC can rate-limit or ban an IP or User-Agent that sends too many requests or errors.
3. **The admin panel.** It controls ingestion jobs, the site basket and server logs.
4. **Data integrity.** Visitors must not be able to change shared data (basket, alerts) or poison the numbers.
5. **The host.** The container, its database volume and the machine it runs on.

Likelihood is rated for an ordinary public hobby site: frequent opportunistic
bots and scanners, occasional curious players, and rarely a determined
attacker.

## Findings and fixes

| # | Threat | Before this review | Fix | Residual likelihood / impact |
|---|---|---|---|---|
| 1 | **Unauthenticated admin actions.** Anyone could trigger jobs, edit the watchlist and basket, and create or delete alerts. | **Critical.** With no `EDEN_ADMIN_TOKEN` set (the default) every mutating endpoint was open. | Admin is now **fail-closed**. Username/password login issues an HttpOnly, SameSite=Strict, Secure-behind-TLS session cookie (12 h, in memory). If no password is configured, a random one is generated and printed to the log. All mutating and admin endpoints need a session or the token. | Low / High |
| 2 | **Password brute force** on `/admin/login` | n/a | 5 failures per IP trigger a 15-minute lockout, plus a 400 ms delay per failure. Login costs 10 rate-limit tokens. Comparisons are constant-time over SHA-256 digests. Attempts are logged. | Low / High. Use a long random password. |
| 3 | **CSRF** against a signed-in admin | n/a | SameSite=Strict cookie. State-changing cookie requests must also pass an `Origin` / `Sec-Fetch-Site` same-origin check. CORS is off by default and never allows credentials. | Very low / Medium |
| 4 | **Request floods / scraping (DoS)** | Medium. No rate limiting and no server read/idle timeouts (slowloris). | Per-IP token bucket (default 10 req/s, burst 60) plus an in-flight API concurrency cap (default 16; `429` + `Retry-After` when saturated). Expensive endpoints (appraisal, arbitrage, heatmap, history, compare, contract search) cost 3–5 tokens. Server read, write and idle timeouts are set, plus a 64 KB header cap. Bodies are size-limited. | Medium / Medium. A distributed flood still needs an upstream CDN/WAF (e.g. Cloudflare) for real protection. |
| 5 | **Memory exhaustion via cache keys.** Query parameters create cache entries. | Medium. Unbounded response cache. | The cache is capped at 256 entries (oldest evicted). Large economics series are never cached and are capped at 60k rows. Rate-limiter buckets are swept after 10 min idle. The session map is capped. The container has a 2 GB memory limit. | Low / Medium |
| 6 | **Burning the ESI error budget.** Arbitrary `regions=` on `/types/{id}/history` queued fetches for regions where the item does not trade, causing ESI 404/400 errors and risking an ESI ban. | **High.** | Requested regions are filtered to those where the item actually trades. The on-demand history queue is capped at 20,000 pending fetches. Unknown type ids never reach ESI once static data is loaded. | Low / High |
| 7 | **Information disclosure** on the public status page (ESI internals, error messages with URLs, run logs) | Medium | `/status` is now a freshness summary only. Errors, run messages, ESI stats, resource usage, config and logs moved to the admin-only `/admin/status` and `/admin/logs`. Internal errors return a generic `internal error`. | Low / Low |
| 8 | **XSS** | Low. React escapes output; item descriptions are rendered as text after tag stripping. | A strict CSP on the SPA (`script-src 'self'`, no inline script, images only from self and `images.evetech.net`, `frame-ancestors 'none'`). `default-src 'none'` on API responses. Plus `nosniff`, `X-Frame-Options: DENY` and Referrer-Policy. | Very low / Medium |
| 9 | **Clickjacking** | Medium | `frame-ancestors 'none'` and `X-Frame-Options: DENY`. | Very low |
| 10 | **SQL injection** | Low. All queries use bound parameters; dynamic SQL only builds `?` placeholder lists. | No change needed. New queries follow the same pattern; table names are never user input. | Very low / High |
| 11 | **Path traversal** in static file serving | Low. Paths are cleaned and joined under the frontend dir. | No change needed. | Very low |
| 12 | **Log injection** via the login username | n/a | Usernames are truncated and control characters replaced before logging. | Very low |
| 13 | **Malicious or huge MER download** (CDN compromise or a wrong `EDEN_MER_BASE`) | n/a | HTTPS to FC's CDN, a 400 MB download cap, a temp file in tmpfs (512 MB), streaming CSV parsing with typed columns. Nothing in the archive is executed or written outside the database. | Very low / Low |
| 14 | **Container escape / host damage** | Medium. The container ran as non-root, but with a writable root FS and default capabilities. | `read_only: true`, `cap_drop: ALL`, `no-new-privileges`, PID and memory limits, a fixed non-root UID, a health check, and a Postgres port never published. | Very low / High |
| 15 | **Secrets in git** | Medium. `.gitignore` missed `backend/*.old.exe` and `.env.*`. | `.gitignore` covers databases, logs, binaries, `.env*` (except `.env.example`) and keys. The admin password is only ever passed by environment. Verified that a fresh `git add -A` picks up no DBs, binaries or logs. | Low / High |
| 16 | **Visitor privacy** | Server-stored watchlist and alerts were shared by everyone and readable by all. | Watchlist, alerts, appraisal text and menu selections are in the browser's localStorage. The server stores no visitor data. `/alerts` (legacy server alerts) is admin-only. | n/a |
| 17 | **Dependency vulnerabilities** | Unknown | Dependabot for Go, npm, Docker and Actions, and CI runs vet, tests, lint and build. Run `npm audit` and `govulncheck ./...` before releases. | Medium / Variable. Keep images rebuilt. |
| 18 | **Spoofed client IPs** to dodge rate limits | n/a | `X-Forwarded-For` is ignored unless `EDEN_TRUST_PROXY=1`, and then the right-most hop is used. | Low. Only enable behind a proxy you control. |

## What remains your responsibility when hosting

- **TLS.** Run behind HTTPS (Caddy, nginx, Traefik or Cloudflare). Session cookies are only marked `Secure` when the app sees TLS (directly or via `EDEN_TRUST_PROXY`). Without TLS the admin password crosses the network in clear text.
- **Volumetric DDoS.** A single small server cannot absorb a large flood. Put the site behind a CDN with DDoS protection if it becomes popular or a target.
- **Strong admin password.** Use 20+ random characters. Restart the container to end every admin session.
- **Patching.** Rebuild the image regularly (`docker compose build --pull`) to pick up Alpine, Go and Node security fixes.
- **Backups.** Snapshot the data volume. The database is rebuildable from ESI, but the Monthly Economic Report backfill and long history take time.
- **ESI etiquette.** Keep `EDEN_USER_AGENT` pointing at a real contact so FC can reach you instead of blocking you.

## Overall likelihood of a disruptive security event

With the fixes above and a TLS proxy in front:

- **Most likely:** a bot or scraper hammering the API. The per-IP rate limit and caching should absorb it, so the impact is a few seconds of slowness. This will happen regularly but mostly unnoticed.
- **Plausible:** a distributed flood large enough to saturate the server's bandwidth or CPU. It is unlikely for a niche site, but nothing at the application level can fully stop it; a CDN can.
- **Unlikely:** an admin takeover. It needs the password, and brute force is throttled to about 20 guesses per hour per IP.
- **Very unlikely:** data tampering, XSS, SQL injection or a host compromise via the app. No known path exists after this review.
