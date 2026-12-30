# VPS Monitor

A personal monitor for one Arch Linux development VPS. Its purpose is to help the owner answer three questions when a coding session stops responding.

- Is the whole server under pressure, or has the development account reached its limit?
- When did the problem start, and when was the last reliable reading?
- Which condition needs attention now?

**Current status — early development.** The last confirmed build prints `VPS Monitor v0.1.0-dev` and exits. The Go module is `vps-monitor`. The initial test command reported no test files. Collection, SQLite, Slack, authentication, the dashboard and deployment are planned. This repository should not yet be relied on for operational alerts.

## Start with the Go application

Use the normal development account, `agent`, in the existing checkout. The owner reported Go 1.27.5 in go.mod. Check the local file before choosing a toolchain. The simple entry point needs Git and Go. It has no database, web server or Slack setup step.

```bash
cd ~/workspaces/personal/vps-monitor || exit 1
whoami
git status --short --branch
go version
go env GOMOD
go list -m
go run ./cmd/vps-monitor
```

If you use another checkout, start from its root. The module command should print `vps-monitor`. The last confirmed application output was

```text
VPS Monitor v0.1.0-dev
```

Returning to the shell immediately is expected. There is no dashboard URL to open at this stage. Keep the existing module name. Reinitializing the module or changing domain records is unnecessary.

### Check a change

```bash
gofmt -l cmd
go vet ./...
go test -count=1 ./...
git diff --check
git diff --cached --check
git status --short
```

The formatter lists files that need attention without changing them. Include other Go directories as they appear. A successful build with no tests only confirms that the packages compiled. Git diff checks cover tracked edits and staged content. Review untracked files separately before staging.

## Project documents

Keep the two root files beside go.mod and the design documents in docs/. These are relative repository links.

| Document | When to use it |
|---|---|
| [Business requirements](docs/business-requirements.md) | Check the 18 requirements, owner workflows, alert thresholds and acceptance examples |
| [Architecture](docs/architecture.md) | Look up package boundaries, metric formulas, JSON, database tables, sockets and Linux permissions |
| [Implementation plan](docs/implementation-plan.md) | Pick the next task, run its tests and check the release and rollback criteria |
| [Coding agent instructions](AGENTS.md) | Review repository conventions, safe test boundaries and handoff expectations |

## First working feature

The first milestone is a script that runs once under an ordinary Linux account. It should produce one JSON object describing CPU, memory and the root filesystem. It should work without a token, network connection or running Go service.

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

### Check the collector after it exists

Run the following from the project root in Bash. The subshell keeps the error settings local. These checks do not contact Slack or write to a database.

```bash
(
  set -eu
  script=collectors/system/metrics.sh
  test -f "$script" || { echo "Collector has not been implemented yet" >&2; exit 1; }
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
| internal/database/, migrations/ | SQLite connections and ordered schema changes |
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

## Reading the planned reports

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

The following are deployment conventions. No configuration values in this section are required for the current entry point.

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
| Collector script missing | Start phase 1B of the implementation plan |
| Memory numbers differ | Compare total and available bytes at similar times, avoiding rounded units |
| A planned directory is absent after checkout | Git tracks files. Create the directory when its first file is needed |

**Next contribution.** Implement the one-shot system collector and synthetic fixtures. Check its output against local tools before adding transport, storage or alert delivery.
