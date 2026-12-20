# Norestic

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the package map, build and test commands.
The executable is `./cmd/norestic`. Build the embedded assets before running it.

- Keep deployment names, credentials and real exports out of the repository.
- Gate administrator actions in both the handler and the template. Keep credentials, paths and backend output out of public responses.
- Use explicit locations and copy sets. A retention warning is advisory. Preserve the last successful snapshot cache when a job fails.
- Keep existing encrypted SQLite databases and the [migration path](docs/migration.md) working.
- Run `go test -race ./...` with the restic CLI installed so the integration test runs.
