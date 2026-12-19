## Summary

Describe the change and why it is needed. Link related issues.

## Type

- [ ] Bug fix
- [ ] Feature
- [ ] Documentation / operations / CI
- [ ] Refactor or performance
- [ ] Dependency or security update

## Testing

- [ ] Backend: `go vet ./...` and `go test ./...`
- [ ] Frontend: `npm ci && npm run lint && npm test && npm run build`
- [ ] Schema drift check (`go -C backend run ./cmd -print-schema postgres` matches `database/schema.sql`), if backend/schema changed
- [ ] Docker build / `docker compose config` (default and `--profile postgres`), if deployment files changed
- [ ] Manual verification (pages/endpoints/jobs/steps):
- [ ] Screenshots attached for UI changes (if applicable)

## Dependency and security checklist

- [ ] No secrets, `.env` files, databases, binaries or logs are committed.
- [ ] New dependencies are necessary, actively maintained, license-compatible and recorded in third-party notices if required.
- [ ] `npm audit --omit=dev --audit-level=high` and `govulncheck ./...` are clean (or any exception is documented with an owner/expiry).
- [ ] Auth/admin/rate-limit/CORS/CSP changes preserve the fail-closed defaults and are covered by tests.
- [ ] User-facing privacy and logging changes are reflected in README/About/SECURITY-REVIEW.

## Formula, data and methodology checklist

- [ ] Any formula, assumption, weighting, fee, retention or rounding change is documented in the relevant methodology/operations doc (for industry: `docs/methodology-industry.md`).
- [ ] Methodology version/date and assumptions are updated where applicable.
- [ ] Regression/golden tests cover the changed calculation or data transformation.
- [ ] API/schema changes are additive or a migration/upgrade impact is described; SQLite and PostgreSQL are both considered.
- [ ] Data-source attribution/terms/rate limits are respected and `THIRD_PARTY_NOTICES.md` / About copy is updated if sources change.
- [ ] Docs/roadmap/security review updated as needed.
