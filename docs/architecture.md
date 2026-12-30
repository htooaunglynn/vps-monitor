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
| Static Astro, TypeScript, Tailwind, Lucide and Chart.js | Serve a small dashboard from Go | Build with Node and pnpm in CI, embed only generated assets |
| WebAuthn via go-webauthn/webauthn | Owner-controlled passkey login | Stable origin, approval and recovery are required before launch |
| Incoming Slack webhooks and Block Kit | Keep reports short and mobile-friendly | Protect each destination URL and respect retry delays |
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
| internal/database, internal/database/migrations | v0.1 | Connections, ordered SQL migrations and repository implementations |
| internal/metrics, internal/ingestion | v0.1 | Schema checks, collection times, queries and source permissions |
| internal/alerts | v0.1 | Deterministic incident transitions using injected time and thresholds |
| internal/notifications | v0.1 | Queue, retry policy, daily digest, message formatting and HTTP client |
| internal/cli, internal/httpserver | v0.1 | Local commands and isolated request handlers. Public routes arrive later |
| collectors/system/metrics.sh | v0.1 | Produce one validated JSON record on standard output |
| collectors/lib | v0.1 | Separate transport, timeouts and error handling from measurement |
| deploy/config.example.toml, deploy/systemd/system | v0.1 | Safe example settings and system unit templates |
| tests/fixtures, tests/integration | v0.1 | Synthetic inputs, temporary databases and mock Slack responses |
| internal/auth, internal/middleware, internal/audit | v0.2 | Invitations, credential checks, sessions and redacted audit history |
| web/src, web/public, web/assets.go, tests/e2e | v0.2 | Astro pages, public assets, Go embedding and Playwright scenarios |
| internal/services, internal/security, internal/vulnerabilities, internal/maintenance | v0.3 | Interpret privileged summaries and compare expected runs |
| collectors/system/{services,security,maintenance}.sh | v0.3 | Read only approved service properties and sanitized outputs |
| internal/users, internal/docker, collectors/user, deploy/systemd/user | v0.4 | Agent observations and rootless Docker integration |
| internal/backup, internal/retention | v1.0 | Verified copies, hourly aggregation and maintenance |
| docs, README.md, AGENTS.md, Makefile, .github/workflows | Foundation onward | Decisions, setup, development boundaries and automated checks |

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

### Timing and calculation example

At 01:25 UTC the example represents 07:55 Myanmar time. A report at 08:00 uses the half-open window from yesterday 08:00 inclusive to today 08:00 exclusive. A sample exactly at the boundary belongs to the next window. Use a separate current-status query if a later value is shown. Repeated report triggers use the same server and local date key.

## 5. Storage model

SQLite stores UTC timestamps and five-minute slot starts as Unix nanoseconds. The four-table design keeps the first version small. Track migration version with SQLite user_version. Enable foreign keys on each connection, set a bounded busy timeout and serialize writes. Use local disk. If WAL is enabled, include its disk use in monitoring and use a consistent backup method.

| Table | Essential fields | Integrity and lookup |
|---|---|---|
| metric_snapshots | id, server_id, source, slot_utc, observed_at, received_at, cpu_percent, memory_total_bytes, memory_available_bytes, mount, disk_used_bytes, disk_available_bytes | Unique server/source/slot/mount, indexed time range, range checks |
| alerts | id, server_id, source, rule, subject, peak_severity, opened_at, last_seen_at, resolved_at, last_value | Partial unique index on server/source/rule/subject for unresolved rows |
| notification_logs | id, event_key, alert_id nullable, destination_alias, safe_payload, state, attempts, next_attempt_at, lease_until, sent_at, completed_at, last_error_code | Unique event key per destination. Index state and due time. Nullable foreign key for daily messages |
| settings | key, value_json, updated_at | Allowlisted nonsecret values and runtime checkpoints only |

Keep deployment paths and defaults in TOML. A validated setting can override a threshold. No command exists yet to edit threshold overrides. Show effective nonsecret values in diagnostics. Fail startup on invalid threshold order. Do not store webhook URLs, collector tokens or raw session cookies in settings.

Expand only as features arrive. v0.2 adds owner, passkeys, auth_invitations, auth_challenges, sessions and audit_logs. v0.3 adds service_snapshots, security_reports, vulnerabilities and maintenance_runs. v0.4 adds user_metrics and docker_snapshots. v1.0 adds metric_hourly. Keep server identity and scoped token references in configuration for one machine. Separate servers, collector_tokens, alert_rules, notification_channels and notification_jobs tables are optional future migrations if runtime management or volume warrants them.

### Incident and notification lifecycle

The current dispatcher is mock-only. It consumes the `mock-incidents` and `mock-daily` aliases, uses a loopback receiver with no redirects or proxy, and checks lease ownership before recording completion. Lease expiry is 30 seconds and the request timeout is five seconds. The local status command shows the latest 20 failures. Live credentials, manual retry commands and live receipt verification remain planned.

- Use the thresholds in business requirements section 5. Persist a unique key such as `arch-dev/disk/42/critical` for each transition and `arch-dev/daily/2026-12-30` for a report. Route by destination alias.
- A worker claims due records with a short lease, releases the transaction, posts with a timeout, then marks provider acceptance. Reclaim expired leases after restart. Preserve event order for each incident. In the transaction that queues a critical message, mark any unsent warning for the same incident as `skipped` so it cannot delay critical delivery.
- Make five normal attempts with delays of 1, 5, 15 and 60 minutes. After the fifth failure, retry only critical messages once an hour while the incident remains unresolved. Respect a longer Retry-After response. Stop on permanent configuration failures and expose a redacted reason in local status. Retry manually after repair.
- A timeout after the provider accepted a message can cause a duplicate. Stable identifiers support diagnosis. Do not promise exactly-once external delivery. Bound backlog and suppress obsolete summaries with an explicit skipped status.
- A full filesystem may prevent recording an alert. Surface a short error in the system journal and stop successful external check-ins if durable writes fail. Do not automatically delete evidence.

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

The current binary supports `version`, `db migrate`, `serve`, `mock-dispatch`, `status` and `cleanup`. The other interfaces are planned. The system route requires a JSON body, a source-scoped bearer token, the configured Linux peer UID and the configured server alias. It returns 204 for new or identical samples, 409 for slot conflicts and 503 for storage failures. The collector retries transient failures at most once within the observation slot. Use distinct HTTP routers for the web and ingestion paths. The web handler must reject ingestion even when a caller has a valid collector token. Keep mutation routes off the public listener except for the required authentication flows.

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

## 8. Backup, capacity and recovery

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
