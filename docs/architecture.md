# VPS Monitor | System architecture and structure

**Design revision** 1.0 · **30 December 2026** · **Go module** `vps-monitor`

[Business requirements](business-requirements.md) · [Implementation plan](implementation-plan.md)

## 1. Baseline and architecture decisions

The last terminal output confirms a Git repository on main, Go 1.27.5, go.mod and cmd/vps-monitor/main.go. The entry point printed a development version. No tests existed. Everything below describes the intended build. The host inventory is historical and must be checked before installation.

Design for one Arch Linux VPS with approximately 2 vCPUs, 7.7 GiB RAM, 4 GiB swap and 100 GiB disk. Use measured totals at runtime. Store UTC timestamps. Format operator views and schedule daily jobs in Asia/Yangon. The system clock may stay in UTC.

| Decision | Reason | Consequence |
|---|---|---|
| Modular Go application using net/http, slog and TOML | One release artifact, explicit package boundaries | Keep slow network calls outside database transactions |
| SQLite via modernc.org/sqlite | Local durable state without a database daemon | Serialize writes, bound reads and rehearse restores |
| Short Bash collectors using jq and curl | Reuse systemd and existing reports | Track failed and missing runs explicitly |
| Static Astro, TypeScript, CSS, Lucide and Chart.js | Serve a small dashboard from Go | Build with Node and pnpm in CI, embed only generated assets |
| WebAuthn via go-webauthn/webauthn | Owner-controlled passkey login | Stable origin, approval and recovery are required before launch |
| Incoming Slack webhooks and Block Kit | Keep reports short and mobile-friendly | Protect each destination URL and bound retries |
| Outbound Cloudflare Tunnel for v0.2 | Preserve SSH-only inbound policy | The login page becomes reachable on the internet. Cloudflare handles web traffic |
| systemd, Make and GitHub Actions | Repeatable builds and supervised services | Review the release source and verify artifact provenance before installing |

No frontend server, container orchestrator, hosted database or continuous collector process is planned. The Go service and later the tunnel are long-running processes.

## 2. Runtime topology

The first release uses only the system collector, local application, SQLite and Slack. The other paths appear in later releases.

```mermaid
flowchart TD
  Devices["Owner on Mac or iPhone"] --> Edge["HTTPS at Cloudflare"]
  Edge --> Tunnel["cloudflared"]
  Tunnel --> Web["Loopback web listener"]
  Web --> App["Go application"]
  Host["System metrics timer"] --> Ingest["Local ingestion socket"]
  Protected["Protected report reader"] --> Ingest
  User["Agent user timer"] --> Ingest
  Ingest --> App
  Admin["Local administrator"] --> Control["Restricted control socket"]
  Control --> App
  App --> DB[("SQLite")]
  App --> Slack["Slack notifications"]
  App --> Check["Independent heartbeat service"]
  DB --> Backup["Consistent backup snapshot"]
  Backup --> Storage["Encrypted offsite copy"]
```

The arrows show logical flow. The tunnel connector initiates the network connection outward. The external heartbeat service must have its own alert path. A missed heartbeat indicates a failure somewhere along that path. It does not identify a power, network or application failure by itself.

### Local setup and publication

The reviewed release installer and installed administrator commands share a local installation lock. The Go entry point dispatches setup through internal/app. The administrator-owned installer handles system changes and runs ordinary monitoring checks under the service identity. The existing status and doctor interfaces with `--config` retain their output formats.

The one-shot setup client sends management requests only to the Cloudflare API. It saves a random ownership marker, hostname, zone, tunnel and DNS IDs and progress flags in `/etc/vps-monitor/setup/state.json`. Atomic replacement and a pending publication flag let a retry distinguish interrupted DNS creation from a previously verified record. The management token stays in memory. Only the dedicated connector receives the separate tunnel token through a systemd credential.

Uninstall is a terminal-only administrator operation under the same installation lock. Preview performs no removal. Local erasure requires typed confirmation. Optional Cloudflare deletion uses a fresh token on stdin and preflights the stored zone, dedicated tunnel and exact rule references. The command prints manual cleanup details before erasing local state. No HTTP handler exposes removal.

The tunnel ends at the dashboard loopback listener. Passkey setup uses the UID-checked administrator socket on the VPS. The browser cannot issue invitations or approve keys. See [setup and rollback](setup.md) for permissions and recovery.

### Accounts and trust

| Principal | Permitted work | Explicit boundary |
|---|---|---|
| root | Install reviewed files, configure units, authorize owner CLI access and run approved protected readers | Never run code from the development tree or trust a checksum supplied only by the builder |
| agent | Develop and test, inspect its own rootless Docker and user services | Cannot write installed binaries, read production database or submit privileged reports |
| vps-monitor | Non-login service account, read ordinary host metrics, persist data, send reports | No sudo, developer home, rootless Docker socket or broad journal access |
| Tunnel service identity | Connect to the loopback web listener | No ingestion or control socket membership and no database access |

For v0.1 the ordinary collector runs as **vps-monitor**, outside the agent user slice. It shares the service trust level. Passing secrets only to the service unit reduces accidental disclosure but does not isolate processes with the same UID. Use a separate collector account if that trust boundary needs to change.

Restrict the ingestion socket by group and then enforce a per-source token and Unix peer identity. Keep the control socket separate and check the administrator's peer UID in the server. Prefer a systemd-created root-only control socket passed to the service. A minimal trusted local client can access it without running the application as root. Run ordinary database and diagnostics operations as the service identity. No web handler can perform an approval or execute a shell command.

## 3. Repository map

The intended project root is `~/workspaces/personal/vps-monitor`. Import internal packages as `vps-monitor/internal/metrics`, for example. Keep the short module name. Empty directories need no placeholder commits.

| Path | First use | Responsibility |
|---|---|---|
| cmd/vps-monitor/main.go | Foundation | Parse commands, construct dependencies and return an exit code |
| internal/app, internal/config | v0.1 | Lifecycle, shutdown, defaults and configuration validation |
| internal/database, migrations | v0.1 | Connections, ordered SQL migrations and repository implementations |
| internal/metrics, internal/ingestion | v0.1 | Schema checks, collection times, queries and source permissions |
| internal/alerts | v0.1 | Deterministic incident transitions using injected time and thresholds |
| internal/notifications, internal/notifications/slack | v0.1 | Queue, retry policy, daily digest, message formatting and HTTP client |
| internal/cli, internal/httpserver | v0.1 | Local commands and isolated request handlers. Public routes arrive later |
| collectors/system/metrics.sh | v0.1 | Produce one validated JSON record on standard output |
| collectors/lib | v0.1 | Separate transport, timeouts and error handling from measurement |
| deploy/config.example.toml, deploy/systemd/system | v0.1 | Safe example settings and system unit templates |
| tests/fixtures, tests/integration | v0.1 | Synthetic inputs, temporary databases and mock Slack responses |
| internal/auth, internal/middleware, internal/audit | v0.2 | Invitations, credential checks, sessions and redacted audit history |
| web/src, web/public, web/assets.go, web/tests | v0.2 | Astro pages, public assets, Go embedding and Playwright scenarios |
| internal/services, internal/security, internal/vulnerabilities, internal/maintenance | v0.3 | Interpret privileged summaries and compare expected runs |
| collectors/system/{services,security,maintenance}.sh | v0.3 | Read only approved service properties and sanitized outputs |
| internal/users, internal/docker, collectors/user, deploy/systemd/user | v0.4 | Agent observations and rootless Docker integration |
| internal/history | v1.0 | Verified copies, hourly aggregation and maintenance |
| docs, README.md, AGENTS.md, .github/workflows | Foundation onward | Decisions, setup, development boundaries and automated checks |

Keep business rules independent of HTTP, Slack and SQL. Inject a clock, metrics store, incident store and delivery client at startup. Tests should drive transitions without waiting five minutes. Keep SQLite migrations embedded in the release. Add the Astro embed package only when its build output exists. A clean v0.1 checkout must build without Node.

## 4. Measurement contract

Use an aggregate CPU reading from two /proc/stat samples about one second apart. Sum user, nice, system, idle, iowait, irq, softirq and steal deltas. Guest time is already included in other fields. Treat idle plus iowait as idle for this chart. Reject invalid counter decreases or a nonpositive total delta. A one-second reading every five minutes can miss spikes. Label it as a sample, not a five-minute mean.

Use MemTotal and MemAvailable in /proc/meminfo. Multiply KiB by 1024. Used memory equals total minus available. Use the root mount only initially. Parse `LC_ALL=C df -B1 --output=used,avail,target /` and calculate disk use as 100 × used / (used + available). This follows the user-available capacity concept. Human-readable df may round up. Reject zero capacity or malformed values. Preserve the mount label and bytes.

### Example payload with synthetic data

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

This example gives 62.5% memory use and 87% disk use. Derive both percentages in Go. Authorize the server and source from local configuration, then compare them with the payload. Never accept caller-supplied alert or recovery instructions.

1. The collector writes one object to stdout. Put bounded diagnostics on stderr and return a nonzero exit code on failure. Do not emit partial success or substitute zero.
2. The transport submits to the local socket with a short timeout. Proposed limits are 16 KiB for system metrics and one retry within the current slot. Never log authentication headers.
3. Reject unsupported schemas, unknown fields, negative bytes, non-finite percentages, memory available above total, wrong mounts and observations over 60 seconds ahead. Reject live submissions older than 15 minutes. Use separate test fixtures for historical imports.
4. Derive the UTC five-minute slot from observed_at. Identical retries return success without repeating side effects. Conflicting data for a used slot returns conflict. Older valid slots can fill history but cannot change the latest state.
5. Within one write transaction insert the sample, update fresh incident state and create any delivery records. Roll back together on error. Commit before attempting Slack. Keep notification retry independent from measurement.

### Step 1C local system ingestion

The top-level `serve --config PATH` command exposes only `POST /api/v1/ingest/system` on a Unix socket. The service owns the socket directory (0700 or 0750) and sets the socket to 0660 or 0600. Require both the configured peer UID and a bearer token from a protected regular file. The token contains 64 hexadecimal characters with an optional final newline. Keep the service group private when using 0640. Credentials and payloads stay out of structured request logs.

Require application/json and exactly the ten schema 1 fields above. UTC timestamps end in Z. The server validates the configured alias, system source, root mount, byte counts and observation window. The fixed slot, maximum age, future tolerance and stale interval are 300, 900, 60 and 900 seconds. The configured body cap cannot exceed 16 KiB. A new committed sample or identical retry returns 204. Conflicting slots return 409, scope or credential failures 403, oversized requests 413, malformed observations 400 and storage failures 503.

Startup uses the existing history schema and preserves SQLite user_version 1 for maintenance compatibility. A separate settings.system_version marks the transactional 1C extension. The extension adds UTC RFC3339 observation time, Unix receipt seconds, incident scope and last value plus a partial unique index for unresolved disk incidents. Legacy rows retain unknown observation times. The service creates empty storage without a backup recipient when the configured file is absent. Use a verified copy before upgrading existing storage.

Disk thresholds are whole percentages ordered recovery < warning < critical. Compare byte counts before rounding. Write the sample, changed incident and pending incident event together. Older slots fill history without changing incidents. At exactly 15 minutes a sample is stale and cannot clear an incident. Identical retries preserve the original receipt time. Status derives freshness from the latest observation and reports waiting, no_data after the initial grace period, fresh or stale.

On startup and hourly, unconfigured backup stores fold up to 500 raw rows older than 30 days through the existing hourly aggregator and expire up to 500 sent records older than 90 days and 500 expired hourly rows. Stores with a backup recipient continue using the verified-backup prune gate. Delivery is optional under step 1D. Deployment readiness notification and production web routes remain separate.

### Phase 4A agent observations

One schema 1 `users` observation carries `server_id`, UTC `observed_at`, `memory`, `services` and `docker`. Docker is nested under the agent source for this phase. All fields are advisory. Never use them to refresh trusted sources or resolve protected incidents.

- Match unified membership under `/user.slice/user-UID.slice` in `/proc/self/cgroup`. Read the account slice including descendants. For memory high, maximum and swap maximum take the tighter setting on that slice and its parent. `"max"` means unlimited. Missing or invalid values are null, including the entire memory object for an unsupported layout. PSI some and full averages are percentages over 10, 60 and 300 seconds with cumulative stall time in microseconds.
- Read cumulative oom and oom_kill from memory.events. The sender stores only slice identity and counters under the private user runtime directory after a 2xx response. Deltas span successful submissions. A changed slice, missing baseline or counter decrease yields null.
- Select up to eight services and eight containers via [local configuration](../deploy/agent.example.json). Send only alias, enumerated state and optional restart count per item. Query the user socket at `/run/user/UID/docker.sock` and require the rootless security option before container inspection. An unreachable engine is unknown. The selected docker.service unit can independently report inactivity. Exclude raw names, paths, process arguments, environment, mounts, files and diagnostics.
- The sender reads only `/etc/vps-monitor-agent/agent.token` for authentication, a regular file owned by agent with mode 0400 containing 32 random bytes encoded as unpadded base64url. Rotate this token independently. Submit as a bearer token to `POST /api/v1/ingest/users` on `/run/vps-monitor-users/ingest.sock`. The users receiver checks the agent peer UID, dedicated credential, source, alias selection and timestamps. It rejects future readings. Only the normalized advisory projection is retained. See [installation and rotation](optional-services.md).

### Phase 4B workloads

The owner-only test dashboard reads `GET /api/v1/workloads` without parameters. It returns the latest advisory projection, agent freshness, last measured memory timestamp, open warning flag and up to 24 hours of memory and maximum readings. The browser aligns these with the existing host metrics by five-minute UTC slot. Missing measurements leave independent gaps. The last observation stays timestamped. At 15 minutes the agent is stale, Docker becomes unknown and current service and container states are withheld.

The fixture engine uses the proposed BR-14 thresholds. Three consecutive readings at or above 90% of a positive finite memory maximum open one warning. A positive OOM kill delta opens it immediately even without a finite maximum. Two consecutive readings strictly below 85% with zero new kills close it. An unknown kill delta blocks recovery. Missing slots break streaks. Duplicate, older and future observations cannot advance the rule. With no finite limit, the harness accepts an independent trusted agent review. There is no browser review action.

User aliases never select an incident key. The agent stream can only update its own memory warning. A user service named SSH cannot change trusted SSH evidence. This replay starts after source authorization and does not verify live socket credentials.

### Phase 3A job reports

The one-shot importer reads sanitized local snapshots for this host only. A reviewed protected reader must obtain evidence from the existing units and their approved outputs. It must never start a job. Native output formats and reader installation remain pending VPS verification. This path exposes no HTTP or socket submission endpoint.

The only inputs are direct children of `/var/lib/vps-monitor-reports` named `clamav-freshclam-once.json`, `vps-malware-scan.json`, `vps-update-check.json` and `vps-vulnerability-audit.json`. Use a root-owned directory (0750) and root-owned regular files (0640) readable by the service group. Group or other writes, links and files over 128 KiB are rejected. Publish atomically after completion and on periodic reconciliation. Retain missed terminal runs across restarts. Withhold a snapshot when the reader cannot establish coverage. An empty array explicitly asserts that no terminal runs were observed.

The [synthetic scanner snapshot](../internal/maintenance/testdata/vps-malware-scan.json) shows all required fields. Only audit runs may include an optional `packages` array. Each entry has a unique package `name` (up to 96 restricted ASCII characters) and boolean `fix_available`. Supply all affected packages, up to 256, matching both counts, or omit the array for a count-only report. Unknown keys, free text and logs are rejected. Keep the database and importer output private.

- Use schema version 1. The source must match the filename stem. All times are UTC RFC 3339 with Z. The snapshot observation must be at most 15 minutes old and at most 60 seconds ahead. Historical runs can arrive inside a fresh snapshot.
- Report timer enablement independently. Set `running_slot` to the current scheduled timestamp only while running, otherwise null. Set `grace_seconds` to measured duration plus margin (1–86399), or zero to leave overdue evaluation off until measured.
- Supply up to 365 terminal runs. The daily Asia/Yangon times in section 7 determine `scheduled_at`. Start cannot precede that slot. Finish must be between start and observation. Exit status is 0–255. Counts are nonnegative. Use findings for detections, available updates or affected packages, and zero for a signature refresh. Only the vulnerability audit can report fixable packages, at most the affected count.
- A complete report requires `none`. Incomplete reports require `execution`, `partial` or scan-only `decoder`. Execution errors and nonzero exits are failed except for scan exit 1 with detections. Other incomplete runs show warning even with zero detections. Completed describes execution only. Detections remain critical and fix availability raises a warning. The importer never clears incidents.
- A fresh enabled feed without the expected result becomes overdue when the observation reaches the deadline. A running job keeps its running state with a separate overdue flag. Missing, unsafe, malformed, stale or conflicting feeds are unavailable. The latest accepted result remains visible separately.

The service stores only validated terminal reports in its private `/var/lib/vps-monitor/maintenance.sqlite` (0600), separate from the test dashboard. Schema 1 keys `maintenance_runs` by source and scheduled UTC Unix second. Each source commits as one transaction. Identical repeats do nothing, conflicts roll back that batch and earlier slots cannot displace newer ones. Reconciliation covers the retained reports supplied by the reader. No run is synthesized for a gap.

### Phase 3B fixture monitoring

The test dashboard replays an in-memory feed for one host in acceptance order. The owner-only `GET /api/v1/security` returns service states, evidence time, coverage, health, four job statuses and a daily preview. It accepts no parameters. Private package names appear only in the detailed audit result. No web write, host command, review action or live subscription is exposed.

- Trusted service observations carry only SSH and Fail2ban systemd ActiveState values and the UFW status line. Only active or confirmed inactive/failed evidence changes incidents. UFW requires an explicit active or inactive firewall status. Other input is unknown. The service reader must authenticate independently before supplying these inputs. Agent data is excluded.
- System samples use distinct five-minute UTC slots. CPU and memory independently open one warning on the third value strictly above 90% and recover on the second consecutive value at or below 85%. A gap breaks both streaks. Optional swap usage is in bytes. Network rates use consecutive cumulative RX and TX byte counters for the same interface divided by elapsed seconds. Missing values, resets and skipped slots produce gaps. These periodic samples can miss spikes.
- Confirmed SSH or UFW inactivity is critical. Fail2ban inactivity is a warning. Stale checks become unknown at 15 minutes and leave incidents open. Health shows the highest open severity with separate coverage. A clear but incomplete view is unknown.
- The engine consumes accepted 3A statuses. Scanner errors, job failures and available security fixes open warnings. Confirmed malware opens a separate critical incident. Recovery requires a trusted local review after detection and a subsequent complete clean run. The test harness supplies review time independently. The operational review path uses the separate local control socket.
- The preview replays evidence strictly before the last 08:00 Asia/Yangon endpoint. The preceding 24 hours supply usage, peaks, sample coverage and security counts. Earlier unresolved incidents carry forward. The digest excludes package names. Operational delivery and collection require host acceptance.

### Timing and calculation example

At 01:25 UTC the example represents 07:55 Myanmar time. A report at 08:00 uses the half-open window from yesterday 08:00 inclusive to today 08:00 exclusive. A sample exactly at the boundary belongs to the next window. Use a separate current-status query if a later value is shown. Repeated report triggers use the same server and local date key.

## 5. Storage model

### Integrated service schema

After the delivery migration, system_version 3 adds signal_state for consecutive slots, observations for normalized user and protected snapshots, optional swap and interface counters on metric_snapshots and reviewed_at on alerts. The writer computes rates only for consecutive slots on the same interface. It reads optional counters locally within ten seconds of the host sample. The schema 1 collector payload stays unchanged. Status adds last_report_end, last_report_state and last_report_sent_at for the daily event. All timestamps in these fields use UTC.

Dashboard queries use read-only history connections. The production identity lives in auth.sqlite with its pinned origin. Only the local UID 0 control listener handles administrative commands and incident review. Database enrollment records jobs and an auth code of 0 for absent, 1 for test and 2 for production. Backup, verify and prune check the store inventory. See [optional services](optional-services.md) for the CLI, socket layout and enrollment sequence.


The four-table design keeps the first version small. Track migration version with SQLite user_version. Enable foreign keys on each connection, set a bounded busy timeout and serialize writes. Use local disk. If WAL is enabled, include its disk use in monitoring and use a consistent backup method.

| Table | Essential fields | Integrity and lookup |
|---|---|---|
| metric_snapshots | id, server_id, source, slot_utc, observed_at, received_at, cpu_percent, memory_total_bytes, memory_available_bytes, mount, disk_used_bytes, disk_available_bytes | Unique server/source/slot/mount, indexed time range, range checks |
| alerts | id, server_id, source, rule, subject, peak_severity, opened_at, last_seen_at, resolved_at, last_value | Partial unique index on server/source/rule/subject for unresolved rows |
| notification_logs | id, event_key, alert_id nullable, destination_alias, safe_payload, state, attempts, next_attempt_at, lease_until, sent_at, last_error_code | Unique event key per destination. Index state and due time. Nullable foreign key for daily messages |
| settings | key, value_json, updated_at | Allowlisted nonsecret values and runtime checkpoints only |

Keep deployment paths and defaults in TOML. A validated setting can override a threshold. Show effective nonsecret values in diagnostics. Fail startup on invalid threshold order. Do not store webhook URLs, collector tokens or raw session cookies in settings.

Expand only as features arrive. v0.2 adds owner, passkeys, auth_invitations, auth_challenges, sessions and audit_logs. v0.3 adds service_snapshots, security_reports, vulnerabilities and maintenance_runs. v0.4 adds user_metrics and docker_snapshots. v1.0 adds metric_hourly. Keep server identity and scoped token references in configuration for one machine. Separate servers, collector_tokens, alert_rules, notification_channels and notification_jobs tables are optional future migrations if runtime management or volume warrants them.

### Incident and notification lifecycle

- Use the thresholds in business requirements section 5. Persist a unique key such as `arch-dev/disk/42/critical` for each transition and `arch-dev/daily/2026-12-30` for a report. Route by destination alias.
- A worker claims due records with a short lease, releases the transaction, posts with a timeout, then marks provider acceptance. Reclaim expired leases after restart. Preserve event order for each incident.
- Proposed delivery policy allows five attempts total, waiting 1, 5, 15 and 60 minutes between failures. Respect a longer Retry-After response. Stop on permanent configuration failures and expose a redacted reason in local status. Retry manually after repair.
- A timeout after the provider accepted a message can cause a duplicate. Stable identifiers support diagnosis. Do not promise exactly-once external delivery. Bound backlog and suppress obsolete summaries with an explicit skipped status.
- A full filesystem may prevent recording an alert. Surface a short error in the system journal and stop successful external check-ins if durable writes fail. Do not automatically delete evidence.

### Step 1D Slack delivery

The system writer migrates settings.system_version from 1 to 2 in one transaction and keeps the shared SQLite user_version at 1. The existing notification_logs rows gain attempts, next_attempt_at, lease_until, retry_after, last_error_code and report_end. Existing pending messages survive. New disk escalations record critical_at to recover severity at an earlier daily cutoff. For older incidents without a transition timestamp only the stored peak is known.

Only the daemon sends. Disabled Slack leaves the queue intact and skips webhook reads. When enabled, validate separate daily and incident secret files with the token file ownership restrictions, a 2 KiB limit and HTTPS Slack incoming webhook URLs. Reject redirects. Send bounded plain text, suppress link previews and record acceptance on a 2xx response with the Slack ok body. Keep URLs, raw errors and response bodies out of diagnostics.

Claim one due event with a 60-second lease, increment attempts and commit before HTTP. The request timeout is configurable from 1 to 30 seconds. An expired lease consumes an attempt. A delayed, failed or held earlier transition blocks later transitions for that incident. Transport errors, 408, 429 and server errors use four configured waits, defaulting to 1, 5, 15 and 60 minutes. Honor longer Retry-After delays for that destination across restarts. Other rejections fail immediately. Manual retry resets only a named failed event and preserves any provider pause. Restored held events are excluded.

The existing timer invokes `report` at 08:00 Myanmar time. This command only queues the latest due date, even on delayed invocation. The first invocation freezes a report for the preceding 288 slots, excluding the endpoint. It includes latest and peak CPU, memory and root disk usage, observation age, gaps and incidents open immediately before cutoff. A missing window reports no samples. The key combines the server alias and local date. Superseded daily work is marked skipped once its lease expires. Run the receiver once to initialize or migrate storage before using report and Slack queue commands.

## 6. Interfaces and identity

| Interface | Proposed contract | Access |
|---|---|---|
| Local ingestion | POST /api/v1/ingest/{system,services,security,maintenance,users,docker} | Unix socket only. Source-specific token and peer checks |
| Local control | auth invite, pending, approve, reject, list, revoke, logout-all | Restricted administrative socket only |
| Local operations | version, doctor, status, db migrate, db backup, db verify, slack status, slack retry-failed | Installed CLI with least required permissions |
| Web authentication | POST /api/v1/auth/register/begin and /finish, login/begin and /finish | Invitation for enrollment, short-lived challenges and rate limits |
| Web session | GET /api/v1/auth/session and POST /api/v1/auth/logout | Valid owner session, origin and CSRF checks for mutations |
| Dashboard | GET /api/v1/overview, /api/v1/alerts, /api/v1/notifications/history and /api/v1/audit-logs | Owner only. Paginate and redact |
| History | GET /api/v1/servers/{id}/{metrics,users,services,docker,security,maintenance} | Owner only. Bound time range, allowed resolution and row limit |
| Health | GET /healthz on a local listener | Minimal response, no configuration or host details |

The CLI names are design contracts, not commands currently installed. Use distinct HTTP routers for the web and ingestion paths. The web handler must reject ingestion even when a caller has a valid collector token. Keep mutation routes off the public listener except for the required authentication flows.

### Phase 2A web reads

`httpserver.NewWebServer` configures a dedicated server at `127.0.0.1:8080`. The application must supply a trusted server alias, session lookup, single-server dashboard reader and clock. The version command starts no listeners. The handler accepts only these GET requests under `/api/v1`.

| Path | Query and response |
|---|---|
| `/overview` | No parameters. Latest system sample or null, server ID, evaluation time and freshness (missing, fresh or stale at 15 minutes). |
| `/servers/{id}/metrics` | Require `range=1h`, `range=24h` or `range=7d` for the configured alias. Return ascending five-minute samples in `items` from the inclusive UTC start to the exclusive request time. Preserve gaps. Allow at most 13, 289 or 2017 rows including partial slots. |
| `/alerts`, `/notifications/history`, `/audit-logs` | Return newest IDs first in `items`. Optional `limit` is 1–100, default 50. Pass the last positive ID as exclusive `before_id` for the next page. Omit payloads, credential material and provider details. |

Each read looks up the SHA-256 digest of a single `__Host-vps-monitor` cookie and requires an approved, unrevoked owner session before absolute expiry. Bearer tokens and forwarded identity headers grant no access. Unregistered paths return 404 before session lookup. All responses carry `private, no-store`. Reads reject bodies and repeated or unknown parameters. Session lookup and storage share a two-second context deadline. Readers must enforce row limits at query time. Backend errors and results above the row or 1 MiB JSON cap return a generic 503.

### Step 1E command contract

The [administrator runbook](step-1e.md) and [example TOML](../deploy/config.example.toml) describe the v0.1 interfaces. All commands below require `--config PATH`. Unknown commands and invalid settings must exit nonzero.

- `doctor` checks settings, permissions, dependencies and enabled credential references offline before startup. It needs no existing database or socket. Run as the configured peer with the private state directory in place. Disabled Slack skips webhook reads and dispatch.
- `serve` initializes empty storage, owns the ingestion listener and runs the durable dispatcher. Bind the configured Unix socket as vps-monitor, explicitly chmod it to 0660 under the private runtime directory and signal systemd READY=1 only after storage and listener readiness. A missing NOTIFY_SOCKET permits foreground use. A configured notification failure stops startup. No TCP listener or administrative API in 1E.
- `collect --config PATH --collector PATH` invokes the fixed installed executable with the configured alias, captures one bounded JSON sample, then submits it to the system endpoint with the token and one bounded same-slot retry. The executable has 10 seconds. Each Unix HTTP attempt has 4 seconds. Verify the peer UID before sending credentials and retry identical bytes only on transport failures, HTTP 408, 429 or 5xx within the observation slot. No DB or Slack access required.
- `report` only queues the latest due local date in SQLite, with a bounded write wait and the same unique key on catch-up. Only the daemon sends messages.
- `status` includes last accepted observation, freshness, incidents, pending counts and distinct slots for the last completed report window. `slack status` shows redacted delivery results. Both are read-only.

### Phase 2C embedded dashboard

Run the [frontend build](../README.md#start-with-the-go-application) before compiling Go. The web package embeds the generated `web/dist` tree, including Astro’s underscore-prefixed assets. The handler serves only the public, data-free page shells at `/login/`, `/invitation/`, `/overview/`, `/history/`, `/security/`, `/maintenance/`, `/alerts/` and `/deliveries/`, their assets, icon and web app manifest. Other requests go to the existing API handler. The root redirects to login.

The browser requests owner data with same-origin credentials and no-store. Pages and API responses also specify no-store. There is no service worker or browser storage of readings. The client clears private content on navigation or session expiry and revalidates on return. It refreshes visible pages every minute. Invitations go in POST bodies. Browser registration and login use SimpleWebAuthn with Go verifying both ceremonies.

The dashboard shows percentages, binary GiB, server-reported freshness, age and Asia/Yangon times. Chart.js draws 1-hour, 24-hour and 7-day series. Gaps break each line. Only complete five-minute slots without a sample count as missing. History also lists readings and gaps as text. Alerts and deliveries use the API cursor in groups of 25.

### Phase 2B test authentication

The `auth-test` command pairs the 2A router with go-webauthn and a dedicated SQLite file (`auth-test.db`, mode 0600) in a developer-owned 0700 directory. Schema version 1 initializes owner, passkeys, auth_invitations, auth_challenges, sessions and audit_logs in a transaction. Use a fresh directory independent of any operational database. Only audit history is populated for the test server. Other reads show empty or missing data.

Authentication requests use Host `monitor.test` and paths under `/api/v1/auth/`. POST requires JSON, exact Origin `https://monitor.test` and at most 64 KiB. The test server shares an in-memory allowance of 30 registration and login requests per minute across clients, including finishes. Restart resets the allowance. Excess requests return 429. Authentication responses are private and excluded from caching.

| Request | Contract |
|---|---|
| POST register/begin | Send an object with the invitation string in `invitation`. Consume its digest once within five minutes. Return creation options and set a two-minute HTTP-only ceremony cookie. |
| POST register/finish | Send the browser credential JSON with the ceremony cookie. Require user verification and the configured RP and origin. Return pending state and an ID derived from the credential ID. No login occurs. |
| POST login/begin | Send `{}` to obtain discoverable credential request options and a new ceremony cookie. Only the latest browser flow retains its cookie. |
| POST login/finish | Send signed credential JSON with the cookie. Verify the owner handle, approved key, challenge, origin, RP, signature and user verification. Update the counter and rotate the session. |
| GET session | Return absolute UTC expiry and the session-bound CSRF token to the authenticated client. |
| POST logout | Send `{}` and the token in `X-CSRF-Token`. Invalidate the session and expire its cookie. |

The server consumes a matching challenge on successful and failed verification. Cookies use Secure, HttpOnly, SameSite Strict and Path /. Session lifetime is 24 hours without sliding renewal. Store only digests of opaque cookie values and invitations. A session lookup rechecks approval. The application records event names and UTC times without tokens or assertion contents.

The local CLI uses only `admin.sock` (0600) inside the private directory. The owning development account is the test administrator. Approval and rejection apply to pending keys, revocation removes associated sessions, and forced logout removes all sessions and challenges. Recovery revokes pending and approved keys, clears sessions, invitations and challenges, and issues one new invitation atomically. See the [test instructions](../README.md#phase-2b-passkey-test-server). The production dashboard uses its own identity and a separate UID 0 control socket.

### Enrollment, login and recovery

1. Finalize the public origin `https://monitor.htooaunglynn.uk` and relying party ID `monitor.htooaunglynn.uk` before production enrollment. Use a separate test origin and database in development.
2. Create a single-use invitation locally, store a digest and expire it after five minutes. Enter it through a form. Keep invitations out of URLs, logs and Slack.
3. Verify a one-use challenge, exact allowed origin, relying party and user verification through the WebAuthn library. Store credential ID and public key as pending. Confirm a matching identifier on the local console before approval.
4. On login, require an approved credential and a fresh verified assertion. Rotate the session identifier. Store only its digest. Use Secure, HttpOnly and SameSite cookies with a configurable 24-hour absolute lifetime. Revoke sessions when their credential is revoked.
5. Require origin and CSRF validation for authenticated changes. Apply bounded request sizes, rate limits and generic failures before exposing the listener. Do not trust arbitrary forwarded headers. Send no-store for private responses and exclude them from service worker caches.
6. For recovery, use existing verified administrative access, revoke lost credentials and active sessions, issue a new invitation and record the operation. Restoring an old database must not reactivate old sessions or revoked credentials. Reconcile with a trusted current record or disable all credentials and re-enroll.

## 7. Installation and schedules

| Location | Ownership and use |
|---|---|
| /opt/vps-monitor/ | Root-owned versioned binary and current release pointer |
| /etc/vps-monitor/ | Root-owned TOML and separate protected credentials for each service |
| /usr/local/lib/vps-monitor/collectors/ | Root-owned reviewed scripts and helpers. No writable parent or sourced file controlled by agent |
| /var/lib/vps-monitor/ | Private service-owned SQLite directory and temporary backup staging |
| /run/vps-monitor/ | Runtime sockets with distinct control and ingestion permissions |
| /etc/systemd/system/ | Root-owned service, socket and timer definitions |
| ~/.config/systemd/user/ under agent | User collector only. Treat everything it submits as untrusted |

Build a reviewed commit in CI without production credentials. Verify the artifact against trusted build provenance and the expected commit before installation. Validate configuration as the service account, take a compatible backup before migrations and preserve the previous release. Use a read-only filesystem where possible, dedicated writable paths, restricted home access and no new privileges. Test each restriction with real collection paths.

| Myanmar time or frequency | Job and identity | Stage |
|---|---|---|
| Every 5 minutes | vps-monitor collects host metrics and records last accepted time | v0.1 |
| 08:00 | vps-monitor creates daily digest | v0.1 |
| On transitions and due retries | Go worker dispatches durable messages | v0.1 |
| 02:00 | clamav-freshclam-once.timer under package-defined identity | Existing, verify |
| 02:30 | vps-malware-scan.timer under root | Existing, verify |
| 04:00 | vps-update-check.timer under root | Existing, verify |
| 04:15 | vps-vulnerability-audit.timer under root | Existing, verify |
| After each job and on reconciliation | Protected reader imports completion, exit status and sanitized findings | v0.3 |
| Every 5 / 15 minutes | Protected reader checks selected services every 5 minutes and SSH/Fail2ban statistics every 15 | v0.3 |
| Every 5 minutes | agent reads its own user services, cgroup counters and rootless Docker | v0.4 |
| 05:00 / 05:30 | Service creates backup, then aggregates and prunes verified eligible data | v1.0 |
| Every 5 minutes | Go reports successful recent durable host collection to an independent receiver | v1.0 |

Use explicit calendar time zones. Allow a missed daily run to catch up once with its date key. Do not backfill missed measurements with current values. Prevent overlapping collectors. A stalled agent must not block host metrics. Record pressure stall information, effective cgroup limits, swap and out-of-memory events where readable. Mark unsupported readings unavailable.

### Phase 5B independent heartbeat

A separate local oneshot reads monitor.sqlite through a read-only connection. Schema v1 records UTC slots, so the sender requires a committed row for the configured server, source `system`, mount `/` and **current** five-minute slot. It trusts the authorized host writer to validate observation time. The timer runs two minutes after each slot starts. Late writes can miss that check-in. Earlier slots, agent data, web availability and completed backups cannot substitute. The 15-minute external alarm interval is measured from the receiver's last acceptance. Check-ins never update measurement freshness.

Each private channel directory contains a single HTTPS URL in receiver.url and a locally generated last-attempt file. A directory lock and atomic synced replacement reserve one attempt per slot before network I/O. A duplicate invocation exits successfully without resending. A missing sample, invalid channel or failed request exits nonzero. Crashes and timeouts can cost a check-in. Wait for a new slot instead of replaying. The empty POST carries no metrics, labels or host identifiers in its body or custom headers. The receiver sees the configured URL, network metadata and timing. Require a direct 2xx within five seconds. Redirects are refused and provider errors are redacted.

Keep the channel outside the backup tree. Disable check-ins during restore until a new live slot exists. The independent receiver owns the critical alarm and recovery via a separate route. See the [test procedure](outage-test.md).

## 8. Backup, capacity and recovery

### Phase 5A local commands

The standalone history schema v1 uses integer Unix seconds in UTC. It implements a single-host subset of section 5 with a fixed backup rule, a pending incident outbox and one settings row holding a known marker, public recipient, companion flags and last successful Myanmar date. The fixture dashboard, live ingestion and Slack dispatch are separate. Each configured database must be present. A directory lock serializes local maintenance commands.

At 05:00 each SQLite file gets a consistent VACUUM INTO snapshot in private staging. Concurrent writes across files can give different snapshot times. Check integrity, foreign keys, version, expected columns and the monitor marker before streaming a tar archive through age X25519. Budget local space for the snapshots and encrypted archive. Only ciphertext goes to the destination. The template expects an independently mounted filesystem at /mnt/offsite with a dedicated private vps-monitor subdirectory **only on the mount**. Leave the underlying mount point empty so a missing mount fails closed. The CLI cannot determine physical independence. Require reliable file and directory sync, hard links for same-day replacements and atomic rename.

Read back the temporary transfer and compare SHA-256 with the local encrypted stream before publication. Reserve monitor-YYYY-MM-DD.tar.age names for this one host. A successful same-day rerun replaces that date. Keep the newest seven daily names after publication. A failed backup opens one critical incident and queues a pending notification. The next successful transfer closes it and queues recovery. Monitor job exits independently because an inaccessible monitor database cannot record its own failure.

At 05:30 pruning requires a successful backup on the same Myanmar date and no open backup incident. Fold only slots strictly older than 30 days into UTC hours by server, source, mount and metric. CPU, memory usage and disk usage are percentages. Each batch checks the expected sample count per group before deleting up to 500 raw rows in that transaction. Later batches merge partial hours by adding sums and counts. Retain an hour until its end reaches the 365-day cutoff. Security reports, scheduled maintenance, audit events and resolved alerts expire strictly beyond 365 days. Sent notifications expire strictly beyond 90 days. Retain unresolved incidents, unsent work and referenced alerts. Earlier committed batches survive a later error and reruns resume from remaining rows.

### Capacity and recovery targets

At five-minute intervals one host produces 288 scheduled records per day and 8,640 per 30 days. At an illustrative 2 KiB each this is 16.875 MiB before indexes, queue, WAL, logs or backup copies. Benchmark with generated history. Target idle Go RSS under 50 MiB, normal RSS under 100 MiB, idle CPU under 1% of one core and ordinary collection under five seconds. Measure tunnel overhead separately.

Use the SQLite backup API or an equivalent consistent snapshot. Check integrity, schema and a known record before counting a copy as verified. Encrypt before transfer to an independent destination. Keep the recovery key outside the VPS. Rotate only after a verified replacement. Keep seven daily copies. An unsuccessful backup must not destroy the last usable copy.

Aggregate before pruning raw rows after 30 days. Store hourly count, minimum, maximum and sum for averages. Never average averages without weights. Keep hourly, security, maintenance, closed incident and audit history for 365 days, completed notifications for 90 days. Apply bounded batches. Preserve open incidents and undelivered work. Keep a basic raw history limit from v0.1 and explicitly document that early raw samples may expire before hourly rollups ship.

Restore first into an isolated directory with outbound delivery disabled. Check integrity, schema compatibility and sample counts. Invalidate temporary authentication state, reconcile credentials, suppress already delivered historical jobs and run read-only smoke tests. Switch only after verification. Preserve the previous database for rollback. If migration compatibility is uncertain, restore the matching binary and database as a pair.

## 9. Technical references

- [Linux proc filesystem](https://docs.kernel.org/filesystems/proc.html) for CPU and memory counter interpretation.
- [SQLite online backup](https://www.sqlite.org/backup.html) for consistent snapshots.
- [Slack incoming webhooks](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) for payload and destination behavior.
- [W3C Web Authentication](https://www.w3.org/TR/webauthn-3/) for origin, relying party and credential verification.
- [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/) for connector and traffic flow.
