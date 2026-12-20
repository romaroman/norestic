# Deploying Norestic

## Two independent instances

Run these from the root of the checkout. The examples work on one machine or separately on two hosts. Both use the same image. The project names create distinct networks and data volumes.

```sh
docker build -t norestic:local .

docker compose -p norestic-home --env-file deploy/home.env up -d --no-build
docker compose -p norestic-home --env-file deploy/home.env logs monitor

docker compose -p norestic-work --env-file deploy/work.env up -d --no-build
docker compose -p norestic-work --env-file deploy/work.env logs monitor
```

Visit [home](http://127.0.0.1:8081) and [work](http://127.0.0.1:8082). Create separate administrators with each instance’s own bootstrap token. The work example requires sign-in for dashboards and monitoring APIs. Liveness and the status-only health check work without a session after setup. Both ports bind to loopback. Use a separate HTTPS hostname per deployment. Configure the proxy to preserve the Host header, restrict who can connect and set `NORESTIC_SECURE_COOKIE=true` for HTTPS.

The example env files contain no secrets. For deployment, copy each to its own protected `.env.home` or `.env.work` file outside version control and adjust the `--env-file` argument. Exported shell variables override Compose env files. Avoid sharing credentials, configuration mounts or encryption keys between projects. Separate hosts are preferable where different people administer Docker.

### Mounts

An optional second Compose file can add read-only local access. Supply only the mounts that instance needs. Use `-f docker-compose.yml -f /path/to/mounts.yml` on each Compose invocation.

```yaml
services:
  monitor:
    volumes:
      - /srv/backups:/backups:ro
      - /srv/monitor/ssh:/home/norestic/.ssh:ro
      - /srv/monitor/rclone.conf:/home/norestic/.config/rclone/rclone.conf:ro
```

Files must be readable by UID 1000. Restrict SSH private key permissions and populate known hosts. Some rclone remotes need to refresh credentials. Provide an appropriate dedicated configuration for those remotes.

### Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `NORESTIC_PORT` | `8080` | Host loopback port in Compose |
| `NORESTIC_PRIVATE` | `false` | Require a session for the dashboard, detailed health and metrics |
| `NORESTIC_SECURE_COOKIE` | `false` | Send cookies over HTTPS only |
| `NORESTIC_WORKERS` | `2` | Concurrent job limit, including downloads, from 1 to 64 |
| `RESTIC_TIMEOUT` | `30m` | Timeout per restic invocation, including checks and downloads |
| `TZ` | `UTC` in Docker | Local calendar, retention and display time zone |
| `RESTIC_ENCRYPTION_KEY` | Generated | Base64 of 32 random bytes, fixed for the life of the database |
| `NORESTIC_SETUP_TOKEN` | Generated at startup before setup | Local setup secret |
| `NORESTIC_ADDR` | `127.0.0.1:8080` natively, `:8080` in Docker | HTTP listener |
| `NORESTIC_DATA` | `data` natively, `/data` in Docker | SQLite and generated key directory |
| `RESTIC_BINARY` | `restic` | Path to the CLI |

Generate an independent key per environment with `openssl rand -base64 32` before the first start. When omitted, Norestic creates a key in the same volume as the database. Anyone with a copy of that volume then has both. Repository configuration uses AES-GCM. Snapshot metadata, cached statistics and repository names are readable in SQLite. Stop the monitor before copying the data volume. Back up the key along with the database and protect both. Use one running process per database. Removing a volume with `down -v` destroys its monitoring history.

### OpenID Connect

Register a confidential authorization-code client with an exact HTTPS redirect ending in `/callback`. Configure `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` and `OIDC_REDIRECT_URL`. Norestic uses the `openid` scope, a nonce and PKCE S256. Choose one admin policy.

- Set `OIDC_ADMIN_SUBJECTS` to trusted subject IDs separated by commas without spaces.
- Or restrict client access at the identity provider to the intended owner **before** enabling `OIDC_FIRST_ADMIN=true`. The first verified sign-in permanently binds the issuer and subject in SQLite. Other identities cannot sign in as administrators. Restarts preserve the binding. If the owner changes, disable first-admin mode and explicitly list the new subject.

OIDC replaces local login while enabled. A pre-existing local administrator is retained and becomes usable again after removing the OIDC settings and restarting. Set `NORESTIC_PRIVATE=true` to require login for reads too. Sessions expire after 12 hours or a process restart. The private dashboard returns 401 for unauthenticated API clients except for `/health` (status only) and `/live` (liveness). Restrict unauthenticated probes at your proxy.

## Fork and release

This project is a fork of [Restic Explorer](https://github.com/tmseidel/restic-explorer). Keep the upstream link and `LICENSE` in distributions. Enable Actions in your fork to use the workflows below.

[GitHub CI](../.github/workflows/ci.yml) verifies pushes and pull requests. The [release workflow](../.github/workflows/docker-publish.yml) runs verification again for a pushed tag such as `v1.0.0`. Only the publish job gets package write permission. It publishes Linux AMD64 and ARM64 to `ghcr.io/<owner>/<repository>` with the version tag, full SHA tag and `latest`. Review package visibility before announcing a public release. The inherited upstream Docker Hub target has been removed. Woodpecker runs verification only, so a master push no longer updates any private registry.

Test a multi-platform build without publishing with

```sh
docker buildx build --platform linux/amd64,linux/arm64 --load -t norestic:go-preview .
```

This needs a builder and local image store supporting multiple platforms. A native `docker build` is sufficient for one host.

After publication, set `NORESTIC_IMAGE` to the exact image and version or digest in each deployment’s private env file. Pull it explicitly before starting. The Compose file defaults to local images to avoid accidental pulls.

```sh
docker compose -p norestic-work --env-file .env.work pull --policy always monitor
docker compose -p norestic-work --env-file .env.work up -d --no-build
```

Check `/live`, the count of monitored repositories, the latest scan and the latest backup time after every upgrade.
