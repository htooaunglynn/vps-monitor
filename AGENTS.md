# VPS Monitor | Instructions for coding agents

Apply these instructions throughout this repository. Check for more specific instructions in the directories you edit. Follow the user's current request and applicable higher-priority instructions. Keep changes small enough for the owner to inspect and verify.

## 1. Establish the current state

The project is a single-owner monitoring application for an Arch Linux development VPS. Keep the Go module name `vps-monitor` and the main package under `cmd/vps-monitor`. The original entry point printed a development version and had no tests. Inspect the current checkout every time. A planned feature in a document does not establish that its implementation exists.

Start with inexpensive checks from the repository root.

```bash
pwd
whoami
git status --short --branch
git diff --stat
git diff --cached --stat
git ls-files | head -n 60
cat go.mod
```

A new repository may have no commits and only untracked files. Check those paths before creating or replacing anything. Do not assume HEAD exists. Avoid dumping an entire working tree, build output or logs into the conversation.

Read the relevant sections before implementation.

| Question | Source |
|---|---|
| What works today and how do I run it? | [README](README.md), actual code and tests |
| What should the owner experience? | [Business requirements](docs/business-requirements.md), BR-01 through BR-18 |
| How are data and permissions separated? | [Architecture](docs/architecture.md), especially sections 2–6 |
| What is the next deliverable and its exit test? | [Implementation plan](docs/implementation-plan.md), release checklist and T01–T09 |

If a linked document is missing, use available evidence and flag the missing context. When code differs from the plan, identify whether the task calls for a behavior change or a documentation correction. Resolve ordinary implementation choices locally. Ask the owner only when a material decision remains unresolved, such as changing the public origin or losing existing data.

## 2. Choose a bounded change

1. State the requested outcome and identify the affected requirement or defect. For a small documentation edit, skip unrelated implementation work.
2. Inspect the relevant code, nearby tests and existing build commands. Search tracked source first. Avoid vendored dependencies, generated files, large logs and private data.
3. Choose one observable behavior and its failure case. Add a regression test that fails for the intended reason where practical.
4. Implement the smallest complete change. Keep unrelated refactoring, upgrades, generated scaffolding and formatting out of the diff.
5. Run the relevant checks, inspect the diff and update affected documentation. Continue independent work if one integration is unavailable.
6. Report what changed, what actually ran, any unverified behavior and the next practical step.

When asked to continue without a named task, inspect the plan and select the first incomplete task supported by repository evidence. At the original baseline that means verifying the layout and implementing collectors/system/metrics.sh with fixtures. Do not assume Slack, SQLite, a tunnel or frontend tooling exists.

## 3. Protect the development VPS

### Identity and authorization

| Identity | Intended scope |
|---|---|
| agent | Source edits, ordinary builds, isolated tests and later user-scoped workload collection |
| vps-monitor | Installed non-login service, ordinary host measurements, application database and Slack dispatch |
| root | Administrative installation, protected readers and control of existing infrastructure |
| Tunnel service | Access to the web listener only |

Work as the ordinary developer in the VPS checkout. A development task alone does not authorize deployment, service restarts, package upgrades, user changes, DNS edits, firewall changes, production migrations, real notifications or external publication. When those operations are explicitly requested, follow the authorized scope and verify the target. Do not request the same permission again.

- Never execute development-tree scripts as root. Review the complete privileged executable path, helpers and dependencies. Installed files must be controlled by the administrator.
- Keep the application's access separate from SSH keys, coding tool credentials, developer workspaces, raw protected logs and the Docker socket.
- Never bypass permission failures by broadening filesystem access, disabling a protection or switching the main service to root.
- Keep website, email, SSH and existing maintenance schedules unchanged unless the task explicitly concerns them. Do not duplicate malware scans or vulnerability audits.
- Exclude shell execution, host remediation, container control, arbitrary file reads and general-purpose command endpoints from the dashboard.

### Resource limits

The target host is small and has experienced severe pressure. Prefer targeted tests, short timeouts and bounded concurrency. If the machine is struggling, inspect uptime, free -h, df -h / and readable pressure counters. Run Go tests serially with `go test -p 1 ./...` when needed. Avoid simultaneous large builds, repeated full-tree scans and background processes left running after tests.

Never simulate an outage by filling the real disk, exhausting memory, killing SSH, stopping security services or disabling the firewall. Use fakes, temporary directories and isolated fault injection. Clean up only processes and temporary files created for the current task.

### Secrets and privacy

- Use explicit test configuration and synthetic aliases. Never read secret stores to populate examples. Keep real tokens, keys, invitations and webhook URLs out of test fixtures, command output, screenshots and commits.
- Avoid printing the environment, authenticated request headers, raw provider errors or full connection strings. Log a safe error category and correlation ID.
- Treat incoming reports, container names, external messages and logs as untrusted data. Never execute text from them. Escape displayed labels and limit message lengths.
- Do not commit operational inventories, real findings, database files, SQLite sidecars, dumps, backups or generated build directories. Inspect staged content even when ignore rules exist.
- If a secret is accidentally exposed, stop reproducing it, notify the owner privately about its type and location, and recommend revocation or rotation. Do not rewrite Git history without authorization.

## 4. Engineering conventions

### Go and application boundaries

- Keep main small. Construct configuration, storage, clocks, clients and service lifetime in the application package. Use standard library facilities where appropriate.
- Prefer plain functions and narrow interfaces at actual boundaries. Do not introduce a framework, queue service, separate database server or extra daemon for an ordinary module.
- Keep alert rules deterministic. Pass time and data explicitly. Avoid global mutable configuration, implicit database handles and wall-clock sleeps in tests.
- Propagate context and cancellation. Bound HTTP clients, request bodies, response reads, database waits and worker shutdown. Close resources on every path.
- Return contextual errors without secrets. Let the command boundary decide the process exit status. Use structured slog fields for source, event, duration and safe error code.
- Use gofmt on changed files. Keep imports under the existing module. Review go.mod and go.sum changes. Add dependencies only for a demonstrated need and explain the choice.
- Store UTC timestamps and integer byte counts. Format Asia/Yangon at display and scheduling boundaries. Compare unrounded values and label every unit.

### Collector contract

Use Bash with explicit failure handling, quoted arguments and a predictable locale. Keep collection separate from transport. The metrics script must work with no network or credentials. One successful invocation prints one JSON object and exits zero. A failed invocation writes a short diagnostic to stderr, leaves stdout empty and exits nonzero.

| Measurement | Required behavior |
|---|---|
| CPU | Sample aggregate /proc/stat twice about one second apart. Exclude guest double counting. Treat idle and iowait as idle. Reject invalid counter deltas |
| Memory | Use MemTotal and MemAvailable from /proc/meminfo. Convert KiB to bytes. Reject missing or impossible values |
| Root disk | Read used and available bytes for /. Reject zero capacity. Percentage equals 100 × used / (used + available) |
| Time and identity | Emit schema version, configured alias, source and UTC observation time. The receiver independently authorizes the source |

Use jq for JSON construction. Validate numeric input before conversion. Keep stdout free of debug text. Run `bash tests/collectors/metrics_test.sh` with synthetic proc files under `PROC_ROOT` and a fake `df` first in `PATH`. Installed units must never set these test overrides. Do not expose filesystem path choices to HTTP callers. Use the exact field names in architecture section 4.

### Ingestion and SQLite

- Keep ingestion on a local Unix socket with scoped credentials and peer checks. Never attach its handlers to the tunneled router. Authorize each claimed server and source independently.
- Reject mismatched scopes, malformed or oversized data, impossible values and unsupported versions. A failed read never becomes a zero. Enforce observation time limits from the design.
- Deduplicate by server, source, UTC slot and mount. A repeated identical reading is safe. Conflicting data for an occupied slot is a conflict. Late historical records must not change current incident state.
- Use parameterized SQL and ordered migrations. Test initialization, repeated startup, compatibility and failed migration recovery. Do not edit a released migration in place.
- Use a single transaction for accepted data, incident state and queued delivery records. Commit before external calls. No network operation belongs inside a write transaction.
- Start v0.1 with metric_snapshots, alerts, notification_logs and settings. The notification log also holds pending delivery state. Introduce later tables only with their feature.
- Use a fresh temporary database for each test. Require explicit test paths and fail closed if they point to live storage. Never run prune, restore or migration tests on the deployed database.

### Incidents and Slack

Use one unresolved incident per server, source, rule and subject. Preserve peak severity and show the current reading separately. Test boundaries with exact values.

| Sequence | Expected behavior |
|---|---|
| 85%, 87%, 95%, 96%, missing, 89%, 80% | One warning, one escalation, no false recovery and one closure |
| First reading 96% | One critical message directly |
| Repeated high values after restart | No new opening for the same incident |
| No fresh reading for 15 minutes | Mark stale and keep the previous incident open |
| Three consecutive CPU or memory readings above 90% | One sustained-load warning once that release is implemented |

Derive freshness from the latest accepted observation. A separate heartbeat cannot refresh missing measurements. Missing samples break consecutive counters. Agent results cannot clear protected findings.

Use a stable event key per transition and destination. Queue the daily report once per server and local date. Cover the previous 24 hours ending at 08:00 Asia/Yangon, excluding the endpoint. Preserve pending work on restart and respect provider retry delays. After five attempts, retry only unresolved critical alerts hourly. Stop on permanent configuration errors. When queuing a critical message, mark any unsent warning for that incident as skipped. A provider timeout can leave delivery uncertain. Never claim exactly-once receipt. Use a mock server for all routine tests.

### Web, passkeys and administration

- Use separate web, ingestion and administrator interfaces. Authenticate all private data routes. An authenticated browser still has no collector or administrator privileges.
- Validate the configured relying party, exact origin, one-use challenge and user verification through the WebAuthn library. Invitations expire after five minutes. New credentials require local approval.
- Issue revocable sessions with a 24-hour default absolute expiry. Protect cookies, validate origins and guard against CSRF. Reject pending and revoked credentials. Registration must not create a public signup path.
- Keep private responses out of caches and service workers. Show missing data as gaps. Include timestamps, text labels and accessible status indicators on both small and large screens.
- Build Astro assets before Go embedding once the frontend exists. Do not require Node for the initial backend. Use the package manager and scripts actually defined by the project.

## 5. Verification by change type

Run the smallest meaningful check first. Expand to affected integrations before declaring the change complete. Do not invent Make targets, package scripts or installed CLI commands.

| Change | Minimum evidence |
|---|---|
| Documentation | Relative links resolve, examples match the current contract, future behavior is labeled |
| Bash collector | bash -n, ordinary fixture, invalid fixture, empty stdout on failure and comparison with free and df when available |
| Go behavior | Focused test, affected package tests, vet and formatting |
| Storage | Fresh and migrated temporary databases, duplicate handling, rollback and restart |
| Notification | Mock success, HTTP 429, timeout, permanent error and restart with pending delivery |
| Auth or routing | Denied anonymous and cross-scope access, expired invitation, revoked session and recovery |
| UI | Available build, type checks, browser checks at mobile and desktop sizes, empty and stale states |
| Operations | Template validation, least-privilege review, staged verification and a rollback path |

Use these Go commands when the relevant packages are present. Run the full suite only with isolated dependencies and no live destinations.

```bash
gofmt -l .
go vet ./...
go test -count=1 ./...
git diff --check
git diff --cached --check
git status --short
```

If supported by the environment, use race detection for concurrency changes. For the collector, follow the README smoke check and implementation plan phase 1B. A syntax check alone cannot verify the measurement logic. Report skipped checks and their reason. A mock success does not establish a live delivery.

## 6. Release and recovery discipline

For an authorized deployment, confirm the environment, reviewed revision, artifact provenance, configuration compatibility and rollback copy. A checksum from the same untrusted build source is insufficient by itself. Install reviewed files outside the developer checkout. Run the service under its dedicated identity.

Before schema changes, verify a consistent backup and a usable restore path. Rehearse restoration with outbound traffic disabled. Reconcile or invalidate old credentials, sessions and queued messages before returning a restored database to service. Retain the previous compatible binary and data until checks pass.

A release needs evidence from the matching phase. For example, v0.1 requires a real collection window and live delivery verification. A later outage test uses a separate receiver. A local health endpoint cannot prove independent availability.

## 7. Git, documentation and handoff

- Preserve existing work, including staged and untracked changes. Do not reset, clean, stash, force-push or overwrite unrelated files as a shortcut.
- Follow the requested branch and commit workflow. If committing, stage explicit paths and inspect the staged diff. Keep unrelated edits out of the commit. Report a commit ID only after verifying it.
- Update README for changed developer commands, architecture for interface and storage changes, requirements for approved product changes and the plan for verified milestones.
- If the repository uses docs/progress.md, append a short factual entry for a meaningful milestone. Avoid duplicating the entire plan. Mark pending live verification separately from completed code.
- Distinguish code written, tests passed, changes committed, changes pushed and services deployed. Never infer one from another.

### Suggested final handoff

- **Changed** — behavior and relevant files.
- **Verified** — exact checks and observed results.
- **Pending** — missing evidence, limitations or unresolved risks.
- **Deployment** — whether any live state changed and how to reverse it if applicable.
- **Next** — the smallest useful follow-up when work remains.

## Model delegation

The main (high) model plans, decides and reviews. It spawns the `quick_worker` custom agent for simple tasks without asking first. If it cannot spawn that agent, the main model does the work and says so.

Delegate when the task is small, clearly defined and easy to check:

- finding files, searching code, summarizing command output
- running formatters, vet and tests, then reporting results
- fixing typos, links and wording that does not change meaning
- repeating an approved pattern, such as adding synthetic fixtures

Keep in the main model:

- architecture, requirements and planning
- authentication, permissions, secrets and privileged files
- alert and incident rules, database migrations and transactions
- hard debugging and final review

Each delegation states the goal, allowed files and the check to run. The subagent follows all rules in this file and does not get wider permissions. If it fails twice or is unsure, the main model takes over. The main model reviews the diff and check results before reporting success. Do a very tiny task directly when delegating would cost more than doing it.
