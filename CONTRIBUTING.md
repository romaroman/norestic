# Contributing to Norestic

Norestic is an independent fork of [Restic Explorer](https://github.com/tmseidel/restic-explorer). Report Norestic issues and submit changes to this fork’s default branch. Follow the [code of conduct](CODE_OF_CONDUCT.md). Include Go, restic and container versions, reproduction steps and redacted logs. Never attach actual credentials, private backup paths, setup tokens or database exports.

## Development

Use Go 1.26 or newer, Node 24 with npm, and restic on PATH on Linux or macOS. Build the embedded frontend before starting the server.

```sh
npm ci --ignore-scripts
npm run build
go run .
```

Open http://127.0.0.1:8080 and use the one-time token printed at startup. The default data directory is `./data`. Rerun the npm build after updating frontend dependencies. Go embeds the files in `web/` on compilation.

## Verification

```sh
gofmt -l *.go
go vet ./...
go test -race ./...
node --check web/static/overview.js
node --test web/*.mjs
docker compose config --quiet
docker build -t norestic:local .
```

The integration test creates a temporary local repository, checks a backup and downloads a TAR, then simulates a failed scan. It skips when restic is missing. CI installs restic. Use synthetic repositories for manual tests.

## Source guide

- `main.go` wires HTTP, shutdown and embedded files. `auth.go` handles local and OIDC login.
- `restic.go` runs bounded jobs, collects metrics and evaluates advisory retention rules.
- `store.go` owns SQLite storage and credential encryption. `import.go` reads [legacy exports](docs/GO_MIGRATION.md).
- `web.go` handles forms and routes. `overview.go` projects public data. Keep paths, credentials and raw command errors out of public responses.
- `web/` holds Go templates, browser assets and chart tests. Use explicit locations and copy sets. Avoid inferring topology from paths, product names or hosts.

For changes to the retained Java implementation, use Java 21, Maven, `mvn test` and any JavaScript tests present under `src/test/js`. Start that stack with `docker compose -f docker-compose.java.yml up --build`. The legacy guides in `docs/` refer to this implementation.
