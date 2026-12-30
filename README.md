# VPS Monitor

A personal monitor for one Arch Linux development VPS. Its purpose is to help the owner answer three questions when a coding session stops responding.

- Is the whole server under pressure, or has the development account reached its limit?
- When did the problem start, and when was the last reliable reading?
- Which condition needs attention now?

**Current status — early development.** The Bash collector and local Unix socket receiver store system readings, disk incidents and queued notifications in SQLite. An opt-in worker exercises Slack delivery against a local mock only. Live delivery, web authentication, the dashboard and deployment remain planned.

## Start with the Go application

Run these commands as `agent` from the repository root. The module declares Go 1.27.5 in `go.mod`. The build uses the TOML and pure Go SQLite modules pinned in `go.mod`. Printing the version needs no configuration.

```bash
whoami
git status --short --branch
go version
go env GOMOD
go list -m
go build -o ./bin/vps-monitor ./cmd/vps-monitor
./bin/vps-monitor
```

The module command should print `vps-monitor`. To run without keeping a binary, use `go run ./cmd/vps-monitor`. Both invocations should print

```text
VPS Monitor v0.1.0-dev
```

Returning to the shell immediately is expected. There is no dashboard URL to open at this stage. Keep the existing module name. Reinitializing the module or changing domain records is unnecessary.

### Check a change

```bash
gofmt -l .
go vet ./...
go test -p 1 -count=1 ./internal/metrics ./internal/alerts ./internal/database ./internal/ingestion ./internal/config ./internal/app ./internal/notifications
git diff --check
git diff --cached --check
git status --short
```

The formatter lists files that need attention. The Linux ingestion tests use temporary sockets, synthetic tokens, temporary databases, Bash, jq, GNU coreutils and curl with Unix socket support. The full module check is `go test -p 1 -count=1 ./...`.

## Local ingestion

Copy `deploy/config.example.toml` to an ignored `config.toml`. Set an absolute database filename in a private directory. For `serve`, set the socket path in a trusted directory, the system collector's numeric UID, and an absolute token file path. The example deliberately leaves the database path empty and the UID unset. Use a random 32-byte token encoded as 64 hex characters in a separate file with mode 0600 or 0640. Restrict group access to the intended service and collector. Never pass the token itself as an argument.

```bash
./bin/vps-monitor db migrate -config config.toml
./bin/vps-monitor serve -config config.toml
```

The receiver migrates on startup and listens only on the configured Unix socket (0660). From another terminal, set `SERVER_ID`, `SOCKET_PATH` and `TOKEN_FILE` to match the local configuration.

```bash
set -o pipefail
SERVER_ID="${SERVER_ID:?}" bash collectors/system/metrics.sh |
  bash collectors/lib/transport.sh "${SOCKET_PATH:?}" "${TOKEN_FILE:?}"
./bin/vps-monitor status -config config.toml
```

Status reads the existing database and reports observation and acceptance times, system freshness, memory and disk usage, active incidents and pending deliveries. `./bin/vps-monitor cleanup -config config.toml` explicitly deletes up to 100 raw readings older than 30 days and 100 sent or skipped messages older than 90 days per invocation. Open incidents and undelivered work are preserved. Raw samples may expire before hourly rollups are available.

## Mock Slack delivery

Use a private development database with synthetic data. Set `incident_destination = "mock-incidents"` in the local configuration before starting ingestion. After migration, start a separate worker from the repository root.

```bash
./bin/vps-monitor mock-dispatch -config config.toml
```

The worker starts its own loopback mock server and polls the existing SQLite queue every ten seconds. It handles only `mock-incidents` and `mock-daily`. It needs no webhook URL. A sent row records mock acceptance only. Stop with Ctrl+C. Restarting reuses pending work and reclaims expired 30-second leases.

After a transient failure, the next four attempts wait 1, 5, 15 and 60 minutes. Longer provider delays take precedence. Only unresolved critical alerts continue hourly after the fifth failure. Permanent configuration errors stop automatically retrying. A timeout after acceptance can produce a duplicate. Run `./bin/vps-monitor status -config config.toml` to inspect the latest 20 failed delivery IDs, attempt counts and safe error codes.

The worker queues one summary per server and Yangon date at or after 08:00. A late start on the same day uses the original cutoff. The report shows the last and peak readings, age at cutoff, coverage, gaps and the open disk incident at generation time. An empty window shows “No data”. Older unsent daily reports are skipped when a newer report is queued.

## Project documents

Keep the two root files beside go.mod and the design documents in docs/. These are relative repository links.

| Document | When to use it |
|---|---|
| [Business requirements](docs/business-requirements.md) | Check the 18 requirements, owner workflows, alert thresholds and acceptance examples |
| [Architecture](docs/architecture.md) | Look up package boundaries, metric formulas, JSON, database tables, sockets and Linux permissions |
| [Implementation plan](docs/implementation-plan.md) | Pick the next task, run its tests and check the release and rollback criteria |
| [Coding agent instructions](AGENTS.md) | Review repository conventions, safe test boundaries and handoff expectations |

## First working feature

Run `bash collectors/system/metrics.sh` as an ordinary Linux user. It prints one JSON object with a one-second CPU sample, memory and root disk bytes, and a UTC timestamp. Set `SERVER_ID` to override the default alias `arch-dev`. Collection needs no token, network connection or running Go service. A failed sample exits nonzero with a diagnostic on stderr and empty stdout.

### Tools by stage

| Stage | Tools | Purpose |
|---|---|---|
| Current entry point | Go, Git | Run the binary and review edits |
| Local measurement | Linux procfs, Bash, jq, GNU df, free | Read and compare host counters |
| Local service | Go SQLite driver, curl, systemd | Store readings and deliver scheduled samples over a local socket |
| Dashboard | Node.js, pnpm, Astro, TypeScript, Tailwind CSS, Chart.js | Build static assets and charts |
| Browser checks | Playwright, Mac and iPhone | Exercise browser behavior and real passkey flows |
| Deployment | Reviewed build, systemd, later cloudflared | Run the application and publish the web interface |

Install only what the current stage needs. Node.js is a build tool for the planned dashboard. The runtime design uses one Go executable with embedded assets.

### Check the collector

From the project root on the Arch Linux development host, use the network-disabled Compose service. It mounts the host tool directories read-only and uses temporary storage for fixtures.

```bash
docker compose -p vps-monitor up -d collector
docker compose -p vps-monitor exec -T collector bash tests/collectors/metrics_test.sh
```

The test script points `PROC_ROOT` at synthetic `/proc` files and prepends a directory containing a fake `df` to `PATH`. Installed units must use the real `/proc` and `df` without these overrides.

Then run the following smoke check in Bash on the host. The subshell keeps the error settings local. These checks do not contact Slack or write to a database.

```bash
(
  set -eu
  script=collectors/system/metrics.sh
  bash -n "$script"
  sample="$(bash "$script")"
  printf '%s\n' "$sample" | jq -es '
    length == 1 and (.[0] |
      .schema_version == 1 and .source == "system" and .mount == "/" and
      (.cpu_percent | type == "number" and . >= 0 and . <= 100) and
      (.memory_total_bytes | type == "number" and . > 0) and
      (.memory_available_bytes | type == "number" and . >= 0) and
      .memory_available_bytes <= .memory_total_bytes and
      (.disk_used_bytes | type == "number" and . >= 0) and
      (.disk_available_bytes | type == "number" and . >= 0) and
      (.disk_used_bytes + .disk_available_bytes > 0))' >/dev/null
  printf '%s\n' "$sample" | jq .
  free -b
  LC_ALL=C df -B1 --output=used,avail,target /
)
```

Example output uses synthetic values.

```json
{
  "schema_version": 1,
  "server_id": "arch-dev",
  "source": "system",
  "observed_at": "2026-12-30T01:25:00Z",
  "cpu_percent": 24.5,
  "memory_total_bytes": 8589934592,
  "memory_available_bytes": 3221225472,
  "mount": "/",
  "disk_used_bytes": 87000000000,
  "disk_available_bytes": 13000000000
}
```

The example represents 62.5% memory usage and 87% disk usage. Memory usage comes from total minus available. Disk usage divides used space by used plus available space. Compare bytes before rounding. Available memory can change while commands run. CPU is a short sample taken about once every five minutes. A brief spike between samples can go unseen.

The smoke check catches common output mistakes. Full validation, timestamp checks, source authorization and duplicate handling belong in the Go service.

## How the planned system works

```mermaid
flowchart TD
  T["Scheduled collectors"] --> I["Local ingestion socket"]
  I --> V["Go validates source and data"]
  V --> D[("SQLite history and incidents")]
  D --> Q["Pending deliveries"]
  Q --> S["Slack"]
  D --> W["Authenticated dashboard"]
  B["Mac or iPhone"] --> C["Cloudflare Tunnel"]
  C --> W
  V --> H["Independent heartbeat after durable write"]
```

The system collector runs outside the development account's resource limits. Separate readers later report protected maintenance results and user workload information. A user report can describe rootless Docker. It cannot close a privileged security incident.

The monitor observes and reports. It has no remote shell, package upgrade, container restart, malware deletion or automatic disk cleanup feature.

### Planned repository layout

Only go.mod and cmd/vps-monitor/main.go were confirmed in the original terminal listing. Other paths are created as their features arrive.

| Path | Contents |
|---|---|
| cmd/vps-monitor/ | Entry point and command selection |
| internal/app/, internal/config/ | Service startup, configuration and shutdown |
| internal/metrics/, internal/ingestion/ | Sample validation, measurement queries and source permissions |
| internal/database/, internal/database/migrations/ | SQLite connections and ordered schema changes |
| internal/alerts/, internal/notifications/ | Incident rules, daily summaries, retries and Slack formatting |
| internal/httpserver/, internal/auth/, internal/cli/ | Separate web, identity and local administration interfaces |
| collectors/system/, collectors/user/, collectors/lib/ | Host scripts, development workload scripts and transport helpers |
| web/ | Static dashboard source and embedded assets |
| deploy/ | Example settings and reviewed systemd templates |
| tests/ | Synthetic fixtures, integration tests and browser scenarios |
| docs/ | Requirements, architecture and release plan |

### Release roadmap

| Release | First usable outcome | Evidence before release |
|---|---|---|
| v0.1 | Host measurements, SQLite, disk warnings and Slack | A 24-hour trial, verified report and restart-safe alert test |
| v0.2 | Passkeys and mobile dashboard | Approved and rejected credential tests, recovery and device checks |
| v0.3 | Security, maintenance and sustained load checks | Real job outcomes plus simulated failure and missing-data cases |
| v0.4 | Account pressure, user services and rootless Docker | Host readings continue when the user collector stops |
| v1.0 | Verified recovery and independent outage detection | Offsite restore, missed heartbeat and rollback rehearsal |

## Reading the mock reports

All stored timestamps use UTC. Daily schedules and owner-facing reports use Asia/Yangon. The daily summary at 08:00 covers the previous 24 hours ending just before 08:00. A complete day contains 288 five-minute slots.

| Observation | Expected behavior |
|---|---|
| First disk reading at 85% | No warning |
| Disk rises above 85% | Open one warning |
| Disk exceeds 95% | Escalate once or open a critical incident directly |
| Disk falls to 89% after a critical event | Show current usage and retain the incident's peak severity |
| No valid sample for 15 minutes | Mark the source stale and preserve any open incident |
| Fresh disk reading at or below 80% | Close the open incident and send one recovery |

If a report is missing, check the last successful collection, pending deliveries and timer execution separately. Slack acceptance does not confirm that a person read the message. A monitor on the same VPS cannot send a reliable alert during a complete outage. That capability depends on the independent receiver planned for v1.0.

## Configuration and operations

The following are deployment conventions. The version command does not load configuration.

| Setting | Proposed default |
|---|---|
| Server alias | arch-dev |
| System collection | Every five minutes |
| Daily and incident destinations | Separate private Slack destinations |
| Local data | /var/lib/vps-monitor/ |
| Installed configuration | /etc/vps-monitor/config.toml |
| Future web listener | 127.0.0.1:8080 behind the tunnel |
| History | 30 days raw, 365 days hourly once aggregation ships |
| Backups | Seven verified daily copies with encrypted offsite storage |

Use development fixtures and mock notification endpoints by default. Keep secrets, invitation codes, tokens, live databases, private reports and backups outside Git. The production service runs as a dedicated non-login user. The administrator installs reviewed artifacts outside the development checkout. Publishing the dashboard does not require moving the existing DNS zone or changing mail records.

## Troubleshooting development

| Symptom | First check |
|---|---|
| Go cannot find the module | Run pwd and go env GOMOD. Return to the folder containing go.mod |
| Go reports an incompatible toolchain | Compare go version with the go directive before changing anything |
| The program prints a version and stops | Expected for the confirmed entry point |
| No test files | Add a behavior test for the feature being developed |
| Collector fails | Check stderr, procfs access, jq and GNU df |
| Memory numbers differ | Compare total and available bytes at similar times, avoiding rounded units |
| A planned directory is absent after checkout | Git tracks files. Create the directory when its first file is needed |

**Next contribution.** Prepare the remaining Phase 1E deployment templates for review. Live delivery requires separate approval.
