# Contributing to Norestic

Norestic is an independent fork of [Restic Explorer](https://github.com/tmseidel/restic-explorer). Report Norestic issues and submit changes to this fork’s default branch. Follow the [code of conduct](CODE_OF_CONDUCT.md). Include Go, restic and container versions, reproduction steps and redacted logs. Never attach actual credentials, private backup paths, setup tokens or database exports.

## Development

Use Go 1.26 or newer, Node 24 with npm, and restic on PATH on Linux or macOS. Build the embedded frontend before starting the server.

```sh
npm ci --ignore-scripts
npm run build
go run ./cmd/norestic
```

Open http://127.0.0.1:8080 and use the one-time token printed at startup. The default data directory is `./data`. Rerun the npm build after updating frontend dependencies. Go embeds the files in `web/` on compilation.

## Verification

```sh
gofmt -l cmd internal web
go vet ./...
go test -race ./...
node --check web/static/overview.js
node --test web/*.mjs
docker compose config --quiet
docker build -t norestic:local .
```

The integration test creates a temporary local repository, checks a backup and downloads a TAR, then simulates a failed scan. It skips when restic is missing. CI installs restic. Use synthetic repositories for manual tests.

## Source guide

- `cmd/norestic` opens the database and starts the server or a one-time import.
- `internal/monitor` defines repository settings, validates credentials and computes schedule and retention decisions.
- `internal/restic` runs the CLI and decodes snapshots and statistics. Keep raw command output out of errors.
- `internal/store` owns SQLite, credential encryption, administrator persistence and [imports](docs/migration.md).
- `internal/server` coordinates jobs, authentication, HTTP handlers and dashboard data.
- `web` embeds the templates and static files. Chart tests run with Node.

Use explicit locations and copy sets. Never infer deployment topology from paths, product names or hosts.
