---
name: Bug report
about: Report something that is broken or looks wrong
title: "[Bug] "
labels: bug
assignees: ""
---

## What happened

A clear description of the bug and where you saw it (page, API endpoint, job or command).

## Steps to reproduce

1.
2.
3.

## Expected behaviour

What you expected instead.

## Environment

- Eden Index version / commit:
- Deployment: native binary / Docker Compose / development (`go run` + `npm run dev`)
- Database: SQLite / PostgreSQL
- OS / browser (if UI):
- Relevant environment switches (for example `EDEN_NO_INGEST`, `EDEN_NO_SDE`, `EDEN_NO_ZKILL`; **never paste passwords or tokens**):

## Logs, screenshots or data

Paste relevant logs, `/api/v1/status` or Data Sources details, error messages or screenshots. Include the job name and timestamps if an ingestion issue. Do not include secrets, `.env` contents or private keys.

## Checks

- [ ] I searched existing issues and the docs (README, docs/OPERATIONS.md, docs/SECURITY-REVIEW.md).
- [ ] I removed secrets and personal data from this report.
- [ ] This is not a security vulnerability (report those privately per SECURITY.md).
