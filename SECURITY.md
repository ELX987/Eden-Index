# Security policy

## Reporting a vulnerability

Please **do not open a public issue** for security problems. Report them
privately with GitHub's "Report a vulnerability" button on the repository's
Security tab, or contact the maintainer in game:
[Larrett G Yassavi](https://evewho.com/character/2112358875).

Include what you found, how to reproduce it and the impact you expect. You
should get a reply within a week. Please give a reasonable time to fix the
issue before disclosing it.

## Scope

In scope: the Go server (`backend/`), the web frontend (`frontend/`) and the
Docker deployment files. Out of scope: Fenris Creations' (formerly CCP's) ESI and CDN services, and
deployments that changed the default hardening (for example by exposing the
database or disabling the admin password).

## Supported versions

Only the latest commit on `main` is supported.

See [docs/SECURITY-REVIEW.md](docs/SECURITY-REVIEW.md) for the current threat
assessment and the protections in place.
