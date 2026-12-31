# VPS Monitor

A personal monitor for one Arch Linux development VPS. Its purpose is to help the owner answer three questions when a coding session stops responding.

- Is the whole server under pressure, or has the development account reached its limit?
- When did the problem start, and when was the last reliable reading?
- Which condition needs attention now?

**Current status — test dashboard.** The optional test server serves the embedded Astro pages, passkey authentication and SQLite audit history. The agent collector runs separately. Live ingestion, host collection, Slack and deployment are still planned. The default dashboard shows missing measurements and empty incident and delivery lists. A separate fixture mode demonstrates the security and resource rules.

## Start with the Go application

Build the static dashboard before running, building or testing Go from a fresh checkout. Rebuild it after frontend edits. The build was tested with Node 26.14.0 and pnpm 11.25.0. The compiled binary needs neither tool at runtime.

```bash
cd ~/workspaces/personal/vps-monitor || exit 1
whoami
git status --short --branch
go version
go env GOMOD
go list -m
pnpm --dir web install --frozen-lockfile
pnpm --dir web check
pnpm --dir web build
go run ./cmd/vps-monitor
```

If you use another checkout, start from its root. The module command should print `vps-monitor`. The last confirmed application output was

```text
VPS Monitor v0.1.0-dev
```

The default command exits after printing the version. Use the test server below to run the dashboard.

### Phase 5C capacity and release readiness

Run the isolated history benchmark on macOS or Linux with Go and `/bin/ps`.

```bash
GOMAXPROCS=2 go test -p 1 -count=1 -tags capacity -run '^TestCapacity$' -v ./internal/history
```

It generates one year of host samples and measures CPU, RSS, history reads, SQLite and WAL file sizes and a local encrypted backup. See the [results and methodology](docs/capacity.md) and [release readiness checklist](docs/release-readiness.md). Live VPS and tunnel measurements remain with the owner.

### Phase 5B independent heartbeat

Run `go test -count=1 -run Heartbeat ./internal/history` with generated SQLite data and a loopback TLS receiver. The local command `vps-monitor heartbeat HISTORY_DIR SERVER_ID CHANNEL_DIR` checks a committed host slot before sending an empty HTTPS POST. Each private channel has its own `receiver.url` and attempt state. No provider is configured. Live host collection and ingestion are prerequisites for enabling the [timer](deploy/systemd/system/vps-monitor-heartbeat@.timer).

See the [heartbeat contract](docs/architecture.md#phase-5b-independent-heartbeat) and owner runbooks for [offline restore](docs/offline-restore.md), [outage testing](docs/outage-test.md) and [rollback](docs/rollback.md).

### Phase 5A backups and retention

Run `go test -count=1 ./internal/history` for generated history, encrypted restore, transfer failures, alert transitions and pruning. Tests create temporary directories and an ephemeral age identity. Live ingestion and Slack dispatch remain pending.

The local CLI expects existing, dedicated directories owned by the caller, mode 0700. For an isolated manual exercise set `AGE_RECIPIENT` to an age X25519 **public** recipient from a separate recovery machine. Keep the identity off the VPS. The following uses a temporary local stand-in for the remote filesystem.

```bash
state=$(mktemp -d)
destination=$(mktemp -d)
go run ./cmd/vps-monitor db init "$state" "${AGE_RECIPIENT:?public recipient required}"
go run ./cmd/vps-monitor db backup "$state" "$destination"
go run ./cmd/vps-monitor db verify "$state"
go run ./cmd/vps-monitor db prune "$state"
```

Initialize once. The command refuses to overwrite an existing monitor.sqlite. It includes maintenance.sqlite and auth-test.db only if present at initialization. Keep test authentication separate from production. Verify checks an unpacked database directory. To check recovery, decrypt the archive offline with age, extract into an empty private directory, run `db verify` there and compare a known reading. Block outbound delivery and reconcile credentials, sessions and pending messages before any restart.

The [backup timer](deploy/systemd/system/vps-monitor-backup.timer) and [prune timer](deploy/systemd/system/vps-monitor-prune.timer) are uninstalled templates. Before enabling either, review the [storage and recovery contract](docs/architecture.md#8-backup-capacity-and-recovery), test the mounted destination and rehearse an offline restore. Pause both timers on failure and preserve verified archives.

### Phase 4B workloads

Open **Workloads** after signing in with [the fixture dashboard](#phase-3b-fixture-dashboard). Compare 24 hours of host and agent memory on the same five-minute timeline. Check the two source ages, agent maximum, pressure, OOM kills and selected services and containers. **Alerts** includes the agent memory warning. Ordinary `serve` mode starts empty.

Run `go test -count=1 ./internal/monitor -run Agent` to replay the [alert and isolation cases](docs/architecture.md#phase-4b-workloads). The fixtures use independent in-memory streams. Live collector ingestion and review commands remain pending.

### Phase 4A agent collector

Run `bash collectors/user/test.sh` with Bash and jq for synthetic checks. No credentials, Docker daemon or Linux host are needed for these tests.

On Arch Linux the standalone [collector](collectors/user/metrics.sh) runs as `agent` with cgroup v2, GNU coreutils, jq, a systemd user manager and the rootless Docker CLI. Use [agent.example.json](deploy/agent.example.json) as the template for an administrator-controlled `/etc/vps-monitor/agent.json`. Map public aliases to the exact local units and containers to check. Use empty objects for empty selections.

- `bash collectors/user/metrics.sh` prints one advisory JSON observation without a credential or submission. This preview has no prior OOM baseline.
- [send.sh](collectors/user/send.sh) adds flock and curl. It needs a dedicated agent credential and an authorized Unix receiver. The receiver and timer are pending. See the [agent contract](docs/architecture.md#phase-4a-agent-observations) before enabling delivery.

### Phase 3A job import

Run `go test -count=1 ./internal/maintenance` for isolated reconciliation tests. The [report contract](docs/architecture.md#phase-3a-job-reports) defines the four approved inputs and includes a synthetic example.

Once protected readers and private storage are provisioned, the installed service account can run `vps-monitor import-jobs`. It prints one JSON array with a status per source. Check each state even on exit zero. A storage failure exits nonzero. No job is launched. Live reader integration, automatic scheduling and dashboard wiring are pending.

### Phase 3B fixture dashboard

Use the [passkey test setup](#phase-2b-passkey-test-server) with `serve-fixtures` in place of `serve`. The `fixture-host` dataset is generated once at startup and ages normally. It reads no host counters, protected files or service state. Restarting generates new examples. The ordinary `serve` mode stays empty.

- **Security** shows SSH, UFW and Fail2ban, scanner quality and private package fix availability.
- **Maintenance** shows scheduled and actual runs and the last 08:00 Myanmar daily report preview.
- **History** switches between usage, swap and network rates. **Alerts** shows open and resolved incidents.

Run `go test -count=1 ./internal/monitor ./internal/maintenance` for the rules and report contracts. The [browser suite](#phase-2c-browser-checks) exercises the fixture dashboard behind a virtual passkey. See the [3B design](docs/architecture.md#phase-3b-fixture-monitoring) for evidence and recovery rules. No live readers, persistent incident worker or Slack delivery are connected.

### Phase 2C browser checks

With loopback port 8080 free, run the following after building Astro. Install Playwright Chromium once if needed.

```bash
pnpm --dir web exec playwright install chromium
pnpm --dir web test
```

The suite builds a temporary Go binary and runs it with a private test directory. Chromium exercises a virtual passkey through the test origin. Synthetic API responses cover measurements, gaps, delivery states and failures. The suite checks desktop and narrow phone layouts, including rotation. Screenshots of synthetic data stay in ignored `web/test-results/`.

### Phase 2B passkey test server

Use a fresh private directory outside the repository. Keep its path short for the Unix socket. Run as the ordinary developer.

```bash
dir=$(mktemp -d /tmp/vps-auth.XXXXXXXX)
printf '%s\n' "$dir"
go run ./cmd/vps-monitor auth-test "$dir" serve
```

In a second terminal set `dir` to the printed directory. The server must be running for local commands. Keep invitation output private.

```bash
go run ./cmd/vps-monitor auth-test "$dir" invite
go run ./cmd/vps-monitor auth-test "$dir" pending
go run ./cmd/vps-monitor auth-test "$dir" approve "$id"
```

Use the invitation within five minutes at registration begin. After registration compare the returned fingerprint with the pending entry and set `id` to the matching value before approval. Then log in separately. The same CLI accepts `list`, `reject "$id"`, `revoke "$id"` and `logout-all`. For lost access, `recover` invalidates all test keys, sessions, unfinished challenges and old invitations, then prints a replacement invitation. Repeat registration and local approval. Stop the server with Ctrl-C. Reusing the directory preserves test state.

The [test API](docs/architecture.md#phase-2b-test-authentication) expects `https://monitor.test`. The listener serves HTTP on 127.0.0.1:8080. For a physical browser, provide a trusted local HTTPS endpoint preserving the Host header. Open `https://monitor.test/invitation/` for enrollment or `https://monitor.test/login/` for sign-in. This command does not configure DNS or TLS. The automated tests generate signed assertions and need no DNS, certificate, external provider or device.

```bash
go test -count=1 ./internal/auth
VPS_MONITOR_TEST_LOOPBACK=1 go test -race -count=1 -p 1 ./...
```

The second command serializes the suites that use port 8080.

### Check a change

```bash
gofmt -l cmd internal web/*.go
go vet ./...
go test -count=1 ./...
git diff --check
git diff --cached --check
git status --short
```

The formatter lists files that need attention without changing them. Include other Go directories as they appear. A successful build with no tests only confirms that the packages compiled. Git diff checks cover tracked edits and staged content. Review untracked files separately before staging.

### Verify the phase 2A web boundary

Run the handler tests with `go test -count=1 ./internal/httpserver`. With loopback port 8080 free, include the TCP check with

```bash
VPS_MONITOR_TEST_LOOPBACK=1 go test -count=1 -v ./internal/httpserver
```

The test starts and closes a fixture server on 127.0.0.1:8080. It checks an owner read and rejected ingestion and control requests. See the [API contract](docs/architecture.md#phase-2a-web-reads) for query limits. The 2B test server connects the same router to persistent sessions and audit history.

## Project documents

Keep the two root files beside go.mod and the design documents in docs/. These are relative repository links.

| Document | When to use it |
|---|---|
| [Business requirements](docs/business-requirements.md) | Check the 18 requirements, owner workflows, alert thresholds and acceptance examples |
| [Architecture](docs/architecture.md) | Look up package boundaries, metric formulas, JSON, database tables, sockets and Linux permissions |
| [Implementation plan](docs/implementation-plan.md) | Pick the next task, run its tests and check the release and rollback criteria |
| [Phase 2D runbook](docs/step-2d.md) | Review publication gates, Cloudflare Tunnel setup, real-device checks and rollback |
| [Coding agent instructions](AGENTS.md) | Review repository conventions, safe test boundaries and handoff expectations |

## First working feature

The first milestone is a script that runs once under an ordinary Linux account. It should produce one JSON object describing CPU, memory and the root filesystem. It should work without a token, network connection or running Go service.

### Tools by stage

| Stage | Tools | Purpose |
|---|---|---|
| Current entry point | Go, Git | Run the binary and review edits |
| Local measurement | Linux procfs, Bash, jq, GNU df, free | Read and compare host counters |
| Local service | Go SQLite driver, curl, systemd | Store readings and deliver scheduled samples over a local socket |
| Dashboard | Node.js, pnpm, Astro, TypeScript, CSS, Chart.js | Build static assets and charts |
| Browser checks | Playwright, Mac and iPhone | Exercise browser behavior and real passkey flows |
| Deployment | Reviewed build, systemd, later cloudflared | Run the application and publish the web interface |

Install only what the current stage needs. Node.js is a build tool for the planned dashboard. The runtime uses one Go executable with embedded assets.

### Check the system collector after it exists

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

The system collector runs outside the development account's resource limits. Separate readers handle protected maintenance results and user workload information. A user report can describe rootless Docker. It cannot close a privileged security incident.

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

The [step 1E administrator runbook](docs/step-1e.md) covers the proposed units, configuration and attested build. Installation is blocked until steps 1B–1D implement the required interfaces.

The following are deployment conventions. No configuration values in this section are required for the current entry point.

| Setting | Proposed default |
|---|---|
| Server alias | arch-dev |
| System collection | Every five minutes |
| Daily and incident destinations | Separate private Slack destinations |
| Local data | /var/lib/vps-monitor/ |
| Installed configuration | /etc/vps-monitor/config.toml |
| Test web listener | 127.0.0.1:8080, no tunnel configured by the test command |
| History | 30 days raw, 365 days hourly in the history store |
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
