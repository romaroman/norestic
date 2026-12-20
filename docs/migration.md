# Moving from Java to Go

Keep the Java service and its database available until the comparison is complete. Use a new Compose project name and port for Go. The two applications do not share a database. You can also start fresh by registering repositories manually. That starts storage history from zero.

## Optional PostgreSQL import

The exporter targets the Norestic Java schema with timing and deduplication columns. It runs a read-only query. It does not read H2 files. Use the same time zone as the old JVM when interpreting timestamps stored without offsets.

Back up the original database. Use the Compose file and project name from your running installation. The last combined source tree is available in [Git history](https://github.com/romaroman/norestic/tree/740650e2bf8aeaf7ffa6e30d395afb0eab4c52d1) if needed. From the new checkout, adjust the paths, role, database and time zone below.

```sh
umask 077
old_compose=/path/to/original/docker-compose.yml
old_project=restic-explorer
docker compose -p "$old_project" -f "$old_compose" exec -T -e PGTZ=UTC db \
  psql -U resticexplorer -d resticexplorer -XAt -v ON_ERROR_STOP=1 \
  < deploy/export.sql > legacy-export.json
```

**The export contains credentials.** Keep it off shared storage. With an encrypted source, load its original base64 key into `NORESTIC_LEGACY_KEY` in your shell. For plaintext sources explicitly run `export NORESTIC_LEGACY_KEY=''`. The destination uses a separate 32-byte key from `RESTIC_ENCRYPTION_KEY` or generates one. The importer rejects decryption failures and unsupported properties. It cannot distinguish an encrypted source declared as plaintext.

```sh
docker build -t norestic:local .
docker compose -p norestic-home --env-file deploy/home.env run --rm --no-deps -T \
  -e NORESTIC_LEGACY_KEY monitor -import /dev/stdin < legacy-export.json
unset NORESTIC_LEGACY_KEY
docker compose -p norestic-home --env-file deploy/home.env up -d --no-build
docker compose -p norestic-home --env-file deploy/home.env logs monitor
```

Import requires an empty repository list. The transaction includes monitors, supported credentials, group names, intervals, retention rules, cached snapshots and up to 360 successful size samples per repository. Duplicate repository names must be resolved first. Command overrides for SSH and rclone require manual migration to dedicated mounted configuration. Empty groups, group descriptions, error logs, old user accounts and complete check history are not transferred. Create a new admin or configure OIDC.

Configure the target mounts **before starting the server**. Enabled repositories are due for a scan at startup and existing check schedules may read all data. Avoid duplicate full checks during parallel operation. Assign locations, copy sets, age limits and pricing explicitly. An operator-generated export can also supply the optional fields `location`, `copySet`, `maxAgeHours`, `rate` and `currency` on each repository. Imported short snapshot IDs become downloadable after a successful rescan supplies full IDs.

Compare the repository count, latest restore points, raw sizes, health responses and historical charts with Java. Remove the sensitive export after verification. For rollback stop the new project with `docker compose -p norestic-home --env-file deploy/home.env stop` and return the proxy to the original Java installation. If you stopped the original stack, restart it with `docker compose -p "$old_project" -f "$old_compose" start` using its original volumes and secrets.
