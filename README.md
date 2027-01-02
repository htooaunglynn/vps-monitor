# VPS Monitor

[![Release build status](https://img.shields.io/github/actions/workflow/status/htooaunglynn/vps-monitor/build.yml?branch=main&label=release%20build)](https://github.com/htooaunglynn/vps-monitor/actions/workflows/build.yml)
[![Latest release including prereleases](https://img.shields.io/github/v/release/htooaunglynn/vps-monitor?include_prereleases&label=release)](https://github.com/htooaunglynn/vps-monitor/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/htooaunglynn/vps-monitor)](go.mod)
[![MIT license](https://img.shields.io/github/license/htooaunglynn/vps-monitor)](LICENSE)

VPS Monitor is a self-hosted monitoring tool for a single Arch Linux VPS. It records CPU, memory and root disk usage in SQLite and shows recent trends on a private dashboard protected by passkeys.

[Install](#one-command-installation) · [Build from source](#start-with-the-go-application) · [Release status](#implementation-progress) · [Documentation](#project-documents) · [License](#license)

## What you can monitor

- **Host health.** Check five-minute readings and see when the last sample arrived. The dashboard flags stale data after 15 minutes.
- **Development workloads.** Enable the optional user collector to compare account resource usage with host usage when a coding session slows down.
- **Disk incidents.** Track warnings, escalations and recoveries. Enable Slack to receive alerts and a daily summary at 08:00 Asia/Yangon.

The Go service accepts measurements over a local Unix socket. The dashboard provides read-only access to monitoring data. Administration stays in the terminal.

**Release status** — The installer can select release candidates. Review the [remaining live checks](docs/release-readiness.md) before relying on alerts.

## One-command installation

Run this in a private terminal on Arch Linux x86-64 with systemd and sudo access.

```bash
curl -qfsSL https://htooaunglynn.github.io/vps-monitor/ | bash
```

Each run selects the most recently published GitHub release, including release candidates. The [launcher](https://github.com/htooaunglynn/vps-monitor/blob/gh-pages/index.html) checks the release installer against GitHub’s SHA-256 digest. It asks before installing missing `jq`. If the newest release lacks a usable `get.sh`, it stops.

For future versions, [GitHub Actions generates and attaches the installer](docs/release-readiness.md#publishing-a-version) from the reviewed build. Unsupported upgrades stop for manual review.

RC.3 starts the wizard on a fresh host, backs up and upgrades a standard running RC.2 installation, or leaves RC.3 unchanged. Keep the private rollback path printed during the upgrade. To finish dashboard setup on RC.3, run `sudo vps-monitor setup`.

### Uninstall from the VPS

The following commands are available in this checkout and require an installed build that includes them. RC.6 does not include uninstall.

```bash
sudo vps-monitor uninstall --preview
sudo vps-monitor uninstall
```

Preview shows the removal plan. Uninstall asks you to type `DELETE` before permanently erasing local data, passkeys, settings and recognized local rollback copies. Cloudflare cleanup is optional. Save the [manual cleanup checklist](docs/setup.md#uninstall-and-clean-up-cloudflare) if you skip it or the token cannot remove a resource.

### Manual verification and version-specific installation

The short command runs code from GitHub Pages. For independent verification before execution, choose a specific release and confirm its provenance first. Dashboard publication requires an active Cloudflare DNS zone. Review [install.sh](deploy/install.sh) and [verify the artifact](docs/step-1e.md#1-check-the-host-and-source-without-sudo). Run only the release installer from private administrator staging. Never run checkout scripts as root.

On a fresh VPS, use the release’s checksum-pinned install command in a private terminal. The installer launches setup. It requires Bash, curl, coreutils, tar, gzip, OpenSSL, awk, procps-ng, util-linux, shadow, iproute2 and synchronized time. It asks before installing missing jq or cloudflared. No Go or Node installation is required on the VPS.

1. Enter the permanent dashboard hostname, such as `monitor.example.org`. Confirm it before passkey storage is initialized. The installer starts local collection and the loopback dashboard with default alerts.
2. Type `?` at the hidden token prompt for the full URL. Paste that URL into your browser’s address bar. Follow the [step-by-step token guide](docs/setup.md#authorize-and-verify) to use the [Cloudflare token template](https://developers.cloudflare.com/fundamentals/api/how-to/account-owned-token-template/). Select the account and limit zone access to the intended domain. Check the five permissions in the [setup runbook](docs/setup.md). Paste the temporary token at the hidden prompt. Revoke it after setup, including on failure.
3. Open the invitation page, enter the five-minute code and register your passkey. Paste the full ID shown by your browser into the trusted terminal to approve that key. Sign in separately.

On a compatible installation with this wizard, use these commands from a trusted administrator terminal.

| Command | Purpose |
|---|---|
| `sudo vps-monitor setup --preview` | Inspect local installation and service status without publishing |
| `sudo vps-monitor setup` | Complete missing steps or resume after interruption |
| `sudo vps-monitor settings` | Enable Slack, agent monitoring, protected summaries or encrypted backups separately |
| `sudo vps-monitor status` | Show local unit status, publication history and monitoring status |
| `sudo vps-monitor doctor` | Check local configuration and show missing services |

The RC.3 archive’s install.sh alone can resume a compatible installation but leaves the old binary in place. Use the version-free command above for automatic upgrades from RC.2. Follow the [upgrade procedure](docs/step-1e.md#2-existing-installation-only) to install newer commands permanently. The release installer also accepts `--preview` or, on fresh hosts, `--advanced` for the original optional prompts and local-only installation. Review [setup and rollback](docs/setup.md) before publishing. A successful wizard run alone does not establish the [live release criteria](docs/release-readiness.md).

## Manual setup

**Start with the [v0.1 VM setup](#set-up-v01-on-an-arch-linux-vm).** The first usable service collects CPU, memory and root disk readings every five minutes, stores them in SQLite and queues disk alerts and a daily report. It uses a private Unix socket. No public port, DNS change or tunnel is required.

## Implementation progress

| Release | Working locally | Still needed |
|---|---|---|
| v0.1 · Host monitor | Collector, authenticated ingestion, SQLite, disk incidents, Slack retries, 08:00 Myanmar report, offline checks and mock readiness | Reviewed Linux artifact, VM installation, 24-hour observation and live Slack receipts |
| v0.2 · Dashboard | Pinned passkey identity, local peer checks and SQLite readers | Approved origin, HTTPS, device and recovery checks |
| v0.3 · Maintenance | Reconciliation, resource trends, persistent warnings and timer templates | Host-specific protected producers, deadlines and installed checks |
| v0.4 · Workloads | Separate users receiver, advisory history, incidents and user timer | Host permissions, workload comparison and credential rotation |
| v1.0 · Recovery | Explicit backup enrollment, pruning, heartbeat and generated-data benchmarks | Provider setup, restore and outage drills, live capacity measurements |

Follow the [optional service rollout](docs/optional-services.md) after the VM trial. The new system schema requires a consistent rollback copy before upgrade.

See the [requirement review](docs/project-review.md) and [implementation plan](docs/implementation-plan.md). The dashboard command `auth-test` is for local development only. Never expose it through a tunnel.

## Set up v0.1 on an Arch Linux VM

Use an x86-64 Arch Linux VM with systemd and a separate administrator login. Follow the [step-by-step installation runbook](docs/step-1e.md) in order. Its Bash blocks cover first installation, upgrades and rollback. Only the build machine needs Go, Node and pnpm.

1. **Check the VM.** Run [the host checks](docs/step-1e.md#1-check-the-host-and-source-without-sudo). Confirm the clock, available memory, disk space, existing timers and required tools. The collector uses Bash, awk, sleep, jq, Linux procfs and GNU df. Compare [one Linux sample](#check-the-system-collector-on-linux) with the host counters as an ordinary user.
2. **Build a reviewed revision.** In a clean checkout of the reviewed `main` tip, run `git rev-parse HEAD`. In GitHub Actions select **Build reviewed VPS Monitor release → Run workflow**, choose `main` and supply the full SHA. A push alone does not start this workflow. Record the successful run ID. On the VM use the download and attestation commands in section 1. Stop if verification fails.
3. **Install the verified files.** For upgrades, [save the stopped installation](docs/step-1e.md#2-existing-installation-only) first. Follow [section 3](docs/step-1e.md#3-install-reviewed-files) to create the non-login service account on first install, protect the token, install the binary and collector under `/usr/local/lib/vps-monitor`, and install only the main service and the collection and report unit pairs. Keep the other templates disabled.
4. **Configure the VM.** Edit `/etc/vps-monitor/config.toml` with `sudoedit`. Set a stable `server_id`, retain the [example paths](deploy/config.example.toml) and leave Slack disabled for the first check. The service creates SQLite storage under `/var/lib/vps-monitor`. systemd creates the directory for `/run/vps-monitor/ingest.sock`.
5. **Start and verify.** Follow [section 4](docs/step-1e.md#4-validate-start-and-observe) for permission checks, offline `doctor`, unit verification, service startup and enabling just the two timers. Wait for the next five-minute slot. These commands can be repeated from a new administrator shell.

```bash
bin=/usr/local/lib/vps-monitor/vps-monitor
config=/etc/vps-monitor/config.toml
systemctl is-active vps-monitor.service vps-monitor-collect.timer vps-monitor-report.timer
systemctl list-timers --all vps-monitor-collect.timer vps-monitor-report.timer
sudo -u vps-monitor "$bin" status --config "$config"
sudo -u vps-monitor "$bin" slack status --config "$config"
```

Look for `system_freshness` equal to `fresh`, a recent `last_observed_at` and plausible percentages. If readings are missing, inspect the collection job exit status and journal in section 4. Avoid manually collecting twice in one slot because different samples for the same slot conflict.

**Optional Slack activation.** Disabled Slack still queues messages. Review pending work before enabling delivery. Use section 3 to provision separate protected daily and incident webhook files, then set `enabled = true` in `[slack]`. Run `sudo -u vps-monitor "$bin" doctor --config "$config"` again. Once ready to send queued messages, run `sudo systemctl restart vps-monitor.service` and repeat the checks above. Keep webhook URLs out of Git, command arguments and logs.

**Acceptance and rollback.** After warm-up, measure a full 08:00–08:00 Asia/Yangon window. Check `last_report_slots` for at least 286 of 288 slots, verify one report by 08:05 and confirm incident delivery separately. Compare `last_report_sent_at` with `last_report_end` (both UTC). A `last_report_state` of `sent` indicates provider acceptance. Verify actual receipt separately. With Slack disabled, delivery remains unverified. If startup or validation fails, [stop timers first and preserve the database](docs/step-1e.md#5-stop-and-roll-back).

## Start with the Go application

Build the static dashboard before running, building or testing Go from a fresh checkout. Rebuild it after frontend edits. The build was tested with Node 26.14.0 and pnpm 11.25.0. The compiled binary needs neither tool at runtime.

```bash
# From the repository root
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

If you use another checkout, start from its root. The module command should print `vps-monitor`. The development command prints

```text
VPS Monitor dev
```

The default command exits after printing the version. Use the test server below to run the dashboard.

### Step 1C local ingestion

Run `go test -count=1 -p 1 ./internal/ingest ./internal/history` for isolated configuration, Unix peer and token, migration, disk incident, duplicate, rollback and retention tests. Tests use temporary data. The local receiver has no TCP listener or web dashboard. With Slack disabled it leaves deliveries queued.

For a local exercise, use a copy of [the example](deploy/config.example.toml) outside the checkout. Set a synthetic server alias, set `peer_user` to the submitting account and use distinct absolute paths for a new monitor.sqlite, ingest.sock and system.token in a private directory owned by the service account (0700). Use a fresh 32-byte random token encoded as 64 hexadecimal characters in a regular 0600 file. Keep Slack disabled. Set `config` to that copy's path in both terminals.

```bash
go run ./cmd/vps-monitor serve --config "$config"
```

In a second terminal, run `go run ./cmd/vps-monitor status --config "$config"`. Status is read-only. It reports observation and receipt time, freshness, latest percentages, open incidents, pending count and the number of system slots in the last completed 08:00 Myanmar report window.

To submit one reading on Linux, use the step 1E command with the same private configuration. It takes the server alias from the configuration and sends one sample over the Unix socket.

```bash
go run ./cmd/vps-monitor collect --config "$config" --collector "$PWD/collectors/system/metrics.sh"
```

Check status again, then stop the local receiver with Ctrl-C. See the [1C contract](docs/architecture.md#step-1c-local-system-ingestion) before using existing storage. A newly created 1C database has no backup recipient. If testing with encrypted backup enabled, initialize the private directory with the existing `db init` command **before** first starting the receiver.

### Step 1D Slack delivery and daily report

Run `go test -p 1 -count=1 ./internal/notifications ./internal/history ./internal/ingest ./internal/app` for the mock delivery, queue, report and CLI checks. The Slack tests use in-memory HTTP mocks by default. Set `VPS_MONITOR_TEST_LOOPBACK=1` for the Slack package alone to exercise local TLS mocks.

Keep `slack.enabled = false` for the local exercise. After the receiver initializes the temporary database, these commands queue the latest due report and inspect delivery state without contacting Slack.

```bash
go run ./cmd/vps-monitor report --config "$config"
go run ./cmd/vps-monitor slack status --config "$config"
```

The existing report timer targets 08:00 Asia/Yangon. Repeated triggers for one local date reuse its event key. With Slack enabled, `doctor` validates both protected webhook files offline. Only `serve` sends messages. An optional `environment` alias in `[report]` labels the server. It defaults to the server alias. Review pending work before enabling dispatch, especially after a restore.

Status includes counts and up to 100 failed event keys with attempt counts and safe error codes. After repairing the destination and checking for possible duplicate acceptance, use `go run ./cmd/vps-monitor slack retry-failed "$event_key" --config "$config"` to requeue one failed event. A timeout can leave acceptance uncertain. See the [delivery contract](docs/architecture.md#step-1d-slack-delivery).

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

Run `go test -count=1 ./internal/history` for generated history, encrypted restore, transfer failures, alert transitions and pruning. Tests create temporary directories and an ephemeral age identity. Live acceptance is pending.

The local CLI expects existing, dedicated directories owned by the caller, mode 0700. For an isolated manual exercise set `AGE_RECIPIENT` to an age X25519 **public** recipient from a separate recovery machine. Keep the identity off the VPS. The following uses a temporary local stand-in for the remote filesystem.

```bash
state=$(mktemp -d)
destination=$(mktemp -d)
go run ./cmd/vps-monitor db init "$state" "${AGE_RECIPIENT:?public recipient required}"
go run ./cmd/vps-monitor db backup "$state" "$destination"
go run ./cmd/vps-monitor db verify "$state"
go run ./cmd/vps-monitor db prune "$state"
```

Initialize once. The command refuses to overwrite an existing monitor.sqlite. Use `db enroll` on existing history to include newly enabled maintenance.sqlite and auth.sqlite stores. Keep test authentication separate from production. Verify checks an unpacked database directory. To check recovery, decrypt the archive offline with age, extract into an empty private directory, run `db verify` there and compare a known reading. Block outbound delivery and reconcile credentials, sessions and pending messages before any restart.

The [backup timer](deploy/systemd/system/vps-monitor-backup.timer) and [prune timer](deploy/systemd/system/vps-monitor-prune.timer) are uninstalled templates. Before enabling either, review the [storage and recovery contract](docs/architecture.md#8-backup-capacity-and-recovery), test the mounted destination and rehearse an offline restore. Pause both timers on failure and preserve verified archives.

### Phase 4B workloads

Open **Workloads** after signing in with [the fixture dashboard](#phase-3b-fixture-dashboard). Compare 24 hours of host and agent memory on the same five-minute timeline. Check the two source ages, agent maximum, pressure, OOM kills and selected services and containers. **Alerts** includes the agent memory warning. Ordinary `serve` mode starts empty.

Run `go test -count=1 ./internal/monitor -run Agent` to replay the [alert and isolation cases](docs/architecture.md#phase-4b-workloads). The fixtures use independent in-memory streams. The separate users receiver and control socket require host validation.

### Phase 4A agent collector

Run `bash collectors/user/test.sh` with Bash and jq for synthetic checks. No credentials, Docker daemon or Linux host are needed for these tests.

On Arch Linux the standalone [collector](collectors/user/metrics.sh) runs as `agent` with cgroup v2, GNU coreutils, jq, a systemd user manager and the rootless Docker CLI. Use [agent.example.json](deploy/agent.example.json) as the template for an administrator-controlled `/etc/vps-monitor-agent/agent.json`. Map public aliases to the exact local units and containers to check. Use empty objects for empty selections.

- `bash collectors/user/metrics.sh` prints one advisory JSON observation without a credential or submission. This preview has no prior OOM baseline.
- [send.sh](collectors/user/send.sh) adds flock and curl. It needs a dedicated agent credential and an authorized Unix receiver. The receiver and timer are optional. See the [agent contract](docs/architecture.md#phase-4a-agent-observations) before enabling delivery.

### Phase 3A job import

Run `go test -count=1 ./internal/maintenance` for isolated reconciliation tests. The [report contract](docs/architecture.md#phase-3a-job-reports) defines the four approved inputs and includes a synthetic example.

Once protected readers and private storage are provisioned, the installed service account can run `vps-monitor import-jobs`. It prints one JSON array with a status per source. Check each state even on exit zero. A storage failure exits nonzero. No job is launched. The reconcile timer connects these results to history and the dashboard once the host supplies trusted summaries.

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

The suite builds a temporary Go binary and runs it with a private test directory. Chromium exercises a virtual passkey through the test origin. Synthetic API responses cover measurements, gaps, delivery states and failures. The suite checks desktop and narrow phone layouts, including rotation. To save synthetic screenshots in ignored `web/test-results/`, run `VPS_MONITOR_SCREENSHOTS=1 pnpm --dir web test`. Normal runs skip PNG capture.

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

[Pull request CI](.github/workflows/ci.yml) runs on every pull request and each new push to it. To merge into `main`, bring the branch up to date and pass **Build and test**. This check builds the dashboard and Go binary, runs Go vet and tests, checks collectors and installers with fixtures, and runs the [Chromium tests](#phase-2c-browser-checks). The release build remains manual.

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

## Check the system collector on Linux

Run the following from the project root in Bash. The subshell keeps the error settings local. These checks do not contact Slack or write to a database.

```bash
(
  set -eu
  script=collectors/system/metrics.sh
  test -f "$script" || { echo "Collector file missing" >&2; exit 1; }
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

### Repository layout

| Path | Contents |
|---|---|
| `cmd/vps-monitor/`, `internal/app/` | Entry point, CLI dispatch and application wiring |
| `internal/ingest/`, `internal/history/` | Configuration, collection, Unix receiver, SQLite, incidents and recovery |
| `internal/notifications/` | Slack message formatting and dispatch |
| `internal/monitor/`, `internal/maintenance/` | Rules, fixtures and job import |
| `internal/httpserver/`, `internal/auth/`, `web/` | Test dashboard, passkeys, frontend sources and browser tests |
| `collectors/`, `tests/` | Host and user collectors, shell fixtures and release checks |
| `deploy/`, `docs/` | Configuration examples, unit templates, requirements and runbooks |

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

For step 1E, run `go run ./cmd/vps-monitor doctor --config "$config"` as the configured peer with the private test configuration above. This offline preflight needs the protected token and state directory. It works before the first `serve` and skips webhook files when Slack is disabled. Run `go test -p 1 -count=1 ./internal/ingest` and `bash tests/collectors/metrics_test.sh` for local fixture checks.

The [manual build](.github/workflows/build.yml) runs `python3 tests/release/check.py STAGE ARCHIVE REVISION` on its own trusted staging tree before attestation. This checks the archive and exercises the staged executable with temporary storage, fake measurements and a mock systemd socket. The [step 1E administrator runbook](docs/step-1e.md) covers provenance verification, installation and the pending live observation window.

The defaults below describe the intended deployment. Running the binary without arguments only prints its version.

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
| Collector script missing | Check the absolute executable path and compare it with the reviewed release |
| Memory numbers differ | Compare total and available bytes at similar times, avoiding rounded units |
| A planned directory is absent after checkout | Git tracks files. Create the directory when its first file is needed |

**Next verification step.** Rehearse the [setup and rollback procedure](docs/setup.md) on disposable Arch hosts and an authorized test zone. Keep the fixture server isolated.

## License

VPS Monitor is licensed under the [MIT License](LICENSE).
