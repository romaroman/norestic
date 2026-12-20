# Norestic

Norestic monitors existing [restic](https://restic.net/) backups. See which backups are overdue, compare copies across storage locations, browse retained snapshots and track how storage changes over time.

Norestic is a Go rewrite of [Tom Seidel’s Restic Explorer 1.1.0](https://github.com/tmseidel/restic-explorer/tree/1.1.0). The fork uses SQLite and serves its dashboard directly from the binary. It adds copy comparisons, storage forecasts and Prometheus metrics. The upstream MIT [license](LICENSE) and Git ancestry are preserved.

## Start a monitor

From a checkout with Docker Compose installed, run

```sh
docker compose up --build -d
docker compose logs monitor
```

Open [the dashboard](http://127.0.0.1:8080/), enter the one-time setup token from the logs and create an administrator. Protect log access. A restart generates a fresh token until setup finishes. To supply your own bootstrap secret, set `NORESTIC_SETUP_TOKEN` before first launch.

For OpenID Connect, follow the [administrator setup guide](docs/deployment.md#openid-connect) before starting the container.

Choose **Add repository**. Provide a unique display name, the address as seen **inside the container**, and the repository password. Backend credentials go in a separate field. The first scheduled scan starts within 15 seconds when a worker is free. The first traversal can take much longer than subsequent scans.

| Backend | Example address | Access |
| --- | --- | --- |
| Local or mounted filesystem | `/backups/documents` | Read-only volume mount |
| S3-compatible | `s3:https://storage.example.org/bucket/path` | AWS access key, secret and optional region or session token |
| Azure | `azure:container:/path` | Account name, key and optional endpoint suffix |
| B2 | `b2:bucket:path` | Account ID and application key |
| REST | `rest:https://backup.example.org/repo/` | Optional REST username and password |
| SFTP | `sftp:user@server:/path` | Mount a dedicated SSH configuration, key and known hosts |
| Rclone | `rclone:remote:path` | Mount a dedicated rclone configuration |

Use the form’s **Supported keys** list for credential names. Enter one `KEY=value` per line. Keep credentials out of URLs. Edits leave blank secrets unchanged. The repository address is fixed to keep history associated with the correct target.

### Locations and copy sets

- **Group** filters the repository dashboard. Use it for a team, application or environment.
- **Location** separates charts. Leave it blank for a single default location.
- **Copy set** links replicas. For example, name two monitors “Invoices east” and “Invoices west”, give them different locations and enter `invoices` in both copy sets. The comparison uses the latest snapshot time and tree from each enabled, successfully scanned repository. A single configured member, paused copy or unsuccessful scan calls for review. It cannot detect a location you never registered.
- **Forecast** is optional. Enter each repository’s cost per decimal TB per 30 days and a common currency within a location. Zero excludes it. Estimates use up to 360 successful scans, with growth extrapolated only after seven days of history within a 30-day window. Transfer, discounts and storage overhead are excluded.

The [overview](http://127.0.0.1:8080/overview) shows a 30-day restore calendar, size and file trends, backup timing when snapshot summaries are available, raw storage and estimated deduplication. Gaps may reflect pruning. A drop of at least 20% against the median of three preceding points is highlighted.

### Monitoring

Open **Jobs** as an administrator to see ongoing work, the last scan or check, and the next scheduled job for each repository. Running jobs appear first, followed by upcoming work and paused repositories. Clearing a job’s error history leaves its current health and cached snapshots intact.

| Endpoint | Purpose |
| --- | --- |
| `/live` | Process and database liveness for Docker |
| `/health` | Status only, available to probes after setup even in private mode |
| `/actuator/health` | Per-repository details under `components.resticMetadata.details` |
| `/api/status` | Overall state, repository statuses and running jobs |
| `/metrics` or `/actuator/prometheus` | Prometheus metrics with repository and location labels |

A failed scan, failed integrity check or overdue backup returns HTTP 503 on the health endpoint. Set **Maximum backup age** to catch a backup job that stopped while the repository remains reachable. Zero disables the age check. Retention gaps are advisory and never trigger HTTP 503. Weekly rules use ISO weeks. A failed scan preserves the previous snapshot cache. Pending scans and an empty installation do not trigger 503, so monitor the repository count and last success time too.

Full checks use `restic check --read-data` and can incur transfer fees. They are off by default. Scans, checks and TAR downloads run without acquiring restic locks. Coordinate maintenance with your backup schedule. Removing a monitor deletes its cached data only. **Unlock** explicitly runs `restic unlock` against the repository and requires write access. Grant read-only access for observation.

## Deploy and upgrade

- [Independent instances, configuration and release workflow](docs/deployment.md)
- [Import Java/PostgreSQL data and roll back](docs/migration.md)
- [Build, run and test from source](CONTRIBUTING.md)

The container includes restic, rclone and OpenSSH. It runs as UID 1000 with a separate SQLite database per instance.

**Access defaults** — Compose publishes on host loopback. After setup, reads are public to anyone who can reach the service, including hostnames, tags, metrics and repository names. Admin access is required for configuration, manual jobs, downloads and viewing paths. For a shared environment enable `NORESTIC_PRIVATE=true` and put the service behind HTTPS with restricted network access.
