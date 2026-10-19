# Contributing

Thanks for helping improve Eden Index!

1. Fork the repository and create a branch.
2. Backend: `cd backend && go vet ./... && go test ./...`
3. Frontend: `cd frontend && npm ci && npm run lint && npm test && npm run build`
4. Open a pull request describing the change and how you tested it.

Guidelines:

- Only use **public** ESI routes and public FC (formerly CCP) data. No SSO, scopes or
  private character data.
- Be a polite ESI client: go through the shared `ESIClient` (rate limiting,
  error budget, caching) and keep a contact User-Agent.
- Personal visitor data (watchlists, alerts, selections) stays in the browser
  (`frontend/src/local.js`), never on the server.
- Keep both SQLite and PostgreSQL working. Queries go through
  `Database.rebind`, and schema changes go in `SchemaSQL`.
- Never commit `.env`, databases or logs.
