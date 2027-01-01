# VPS Monitor | Phase-by-phase implementation plan

**Planning baseline** 30 December 2026 · **Owner** Htoo Aung Lynn · **Current milestone** Foundation verification

[Business requirements](business-requirements.md) · [System architecture](architecture.md)

## 1. Start here

The repository is `~/workspaces/personal/vps-monitor` on the development VPS. Keep `module vps-monitor`. The project is still at the development entry point. This plan organizes the original eight workstreams into five usable releases. The checklist records evidence, not estimated percentage complete.

- [x] Create the project directory and initialize Git on main.
- [x] Verify the environment as reported by the owner.
- [x] Initialize the module and run the development binary.
- [x] Run formatting, vet and go test. The last run reported no test files.
- [ ] Verify the proposed directories, .gitignore and any existing documentation.
- [ ] Integrate the three documents, add repository guidance and review staged files.
- [ ] Implement and verify the first collector.
- [ ] Create the first reviewed local commit if one does not already exist.

### First working session

Run these read-only checks as agent. They do not install software or change the host.

```bash
cd ~/workspaces/personal/vps-monitor || exit 1
pwd
whoami
git status --short --branch
git log -1 --oneline 2>/dev/null || echo "Check whether this repository has its first commit"
go list -m
find . -maxdepth 3 -path './.git' -prune -o -print | sort
```

Expected module output is `vps-monitor`. If the user, path or module differs, resolve that mismatch before editing. Inspect existing documentation before copying these files into docs/. Merge any nonempty architecture draft. Keep all three filenames together for relative links.

If missing, create only directories needed for the first slice.

```bash
mkdir -p collectors/system tests/fixtures internal/metrics docs
```

Write the measurement script before implementing Slack or the database. Its first version must work from a terminal with no tokens, network requests, service installation or root access. Use the example JSON and formulas in architecture section 4.

## 2. Release sequence and dependencies

| Release | Usable outcome | Depends on | Requirement IDs |
|---|---|---|---|
| v0.1 | Local history, disk alerts and daily Slack report | Go entry point and local tools | BR-01 to BR-06 |
| v0.2 | Private data behind passkeys, responsive dashboard and HTTPS | Stable history queries and safe recovery | BR-07 to BR-10 |
| v0.3 | Security, maintenance and resource trends | Validated source isolation and verified job outputs | BR-11 to BR-13 |
| v0.4 | Development account and rootless Docker visibility | Separate user permissions and freshness handling | BR-14 to BR-15 |
| v1.0 | Tested recovery, operations and independent outage detection | Earlier releases verified together | BR-16 to BR-18 |

Use one small change at a time. A working collector can be committed before a Slack destination exists. Record any blocked live check as pending and proceed with independent local work. The release remains unverified until its live checks pass.

## 3. Phase 1 | v0.1 monitoring foundation

**Goal.** Obtain one reliable local sample, preserve it, turn it into a disk decision and deliver an actionable report. This phase needs no DNS or public listener.

### 1A. Establish development boundaries

- [ ] Review .gitignore against local configuration, secrets, SQLite sidecars, backups, logs and build artifacts. Check tracked files separately.
- [ ] Add repository instructions covering agent-only development, isolated test databases, mock HTTP clients, redacted fixtures and preservation of unrelated changes.
- [ ] Explain build and test commands in README. Keep real infrastructure findings in private operational records.
- [ ] Review the current system and user timers, effective memory limits and available host capacity before introducing new services. Record observations with dates. Never assume an older screenshot reflects current state.

### 1B. Build the measurement script

- [ ] Implement collectors/system/metrics.sh. Parse two CPU readings, available memory and the root filesystem. Emit a single object with UTC time and integer byte counts.
- [ ] Set a predictable locale. Fail clearly on absent files, impossible counters, missing mount or unsuccessful commands. Use a fixture input path in tests without accepting arbitrary paths from web clients.
- [ ] Test ordinary values, low memory, a CPU counter reset, a zero denominator and malformed disk output. Confirm errors leave stdout empty.
- [ ] Compare with the following commands once the script exists.

```bash
bash -n collectors/system/metrics.sh
(
  set -e
  sample="$(bash collectors/system/metrics.sh)"
  printf '%s\n' "$sample" | jq -es '
    length == 1 and (.[0] |
      .schema_version == 1 and .source == "system" and
      .mount == "/" and
      (.cpu_percent | type == "number" and . >= 0 and . <= 100) and
      (.memory_total_bytes | type == "number" and . > 0) and
      (.memory_available_bytes | type == "number" and . >= 0) and
      .memory_available_bytes <= .memory_total_bytes and
      (.disk_used_bytes | type == "number" and . >= 0) and
      (.disk_available_bytes | type == "number" and . >= 0) and
      (.disk_used_bytes + .disk_available_bytes > 0))'
  printf '%s\n' "$sample" | jq .
  free -h
  df -h /
  free -b
  LC_ALL=C df -B1 --output=used,avail,target /
)
```

The jq expression is a smoke check. The Go decoder must enforce the full contract. Compare memory total exactly and allow for time differences in available memory. Compare disk bytes before rounding. Confirm CPU using a matching sampling interval or a deterministic fixture. For a total delta of 200 and idle plus iowait delta of 150, expect 25% CPU.

**Checkpoint.** Review `git status --short`, stage only intentional paths, inspect `git diff --cached` and run `git diff --cached --check`. Suggested local commit subject is `feat: collect host metrics as validated JSON`. Do not include runtime samples or credentials.

### 1C. Store history and identify incidents

Verified locally with disposable SQLite files and Unix sockets. Replaying a 1B fixture through the CLI across a restart retained one pending disk warning. The receiver queues events locally. Live Linux verification and delivery remain pending.

- [x] Load validated configuration and structured logging. Implement a temporary database for tests and an explicit deployment path for real data.
- [x] Add the four initial tables, schema version handling, uniqueness constraints and a migration test from an empty database. Test a second startup and failed migration.
- [x] Add the local ingestion socket, source authorization, strict decoding and server-side calculation. Verify duplicate, conflicting and out-of-order samples.
- [x] Build the disk state machine as a pure Go function. Test both strict thresholds, direct critical opening, recovery at 80%, missing data and restart persistence.
- [x] Commit the measurement, alert and pending message together. Force a write failure and confirm no partial state.
- [x] Provide local status showing last accepted time, active incidents, stale sources and pending delivery count. Add bounded cleanup of expired raw and completed delivery history.

### 1D. Deliver the report

Verified with temporary SQLite databases and mock HTTP endpoints only. Live delivery and timer execution are pending.

- [x] Implement Slack formatting against a mock endpoint. Use a test alias. Keep real destinations outside Git and omit webhook URLs from errors.
- [x] Implement the persistent dispatcher, leases, retry delays, permanent failures and failed-delivery inspection. Test timeout after acceptance, HTTP 429, server error, bad destination and application restart.
- [x] Generate the previous 24-hour summary at 08:00 Myanmar time. Test date rollover, zero samples, partial history, duplicate triggers and a delayed run.
- [ ] Configure approved private destinations before live delivery. Confirm exactly which channel receives each type. Use a labeled test event and verify actual receipt when authorized.

### 1E. Install and observe

- [x] Exercise offline doctor, bounded collection, mock systemd readiness and archive checks with local fixtures. See the [administrator runbook](step-1e.md) for live verification.

- [ ] Build from a reviewed commit in CI. Record revision and authenticated artifact provenance. Verify before the administrator installs it.
- [ ] Provision the non-login service identity, protected configuration, private data directory, socket and reviewed scripts outside the checkout. Confirm the agent cannot modify installed files.
- [ ] Check unit definitions, start the service and enable only the new collection and report timers. Leave existing maintenance jobs untouched.
- [ ] Observe a complete 24-hour window after warm-up. Expect at least 286 distinct valid slots out of 288, one report by 08:05 and no unexplained duplicates. Test disk transitions with isolated synthetic data. Never fill the real disk.

**Exit evidence.** Save redacted sample comparisons, Go test output, timer execution times, counts, a mock failure trace and confirmation of live delivery. If Slack is unconfigured, mark delivery pending.

**Rollback.** Stop the new timers first, then the new service. Preserve the database and logs. Restore the previous compatible release if available. Existing SSH and maintenance timers remain independent.

## 4. Phase 2 | v0.2 dashboard and passkeys

**Goal.** Read private history on Mac and iPhone while keeping ingestion and administration local.

Use the [phase 2D runbook](step-2d.md) for publication gates, device verification and rollback. Live checks remain pending.

- [ ] Confirm the final hostname, exposure choice and recovery access. Verify the existing provider firewall and local rules before publishing. Retain Cloudflare DNS and leave existing mail, web and SSH records unchanged.
- [x] Build static Astro pages for login, invitation, overview, resource history, alerts and delivery status. Display units, source age, gaps and last update. Add an installable manifest without caching private data.
- [x] Embed the generated assets in Go. Add bounded read APIs with owner authorization. Test empty data, loading, stale history, expired sessions and connection errors.
- [x] In the isolated test database, add the owner and authentication migrations. Implement five-minute single-use invitations, pending credentials, protected local approval, verified login and 24-hour sessions. Record audit events without secret values.
- [x] Exercise recovery on the test origin with a synthetic authenticator. Try an expired invitation, replayed challenge, unapproved credential, wrong origin, revoked session and forced logout. Verify login rate limiting and cross-site request protection.
- [x] Verify the isolated 2A router on 127.0.0.1:8080 with synthetic owner sessions, bounded reads, no-store headers and 404 responses for ingestion and control paths.
- [x] Connect the test server to persistent sessions and audit history. Verify the local socket and web listener together.
- [ ] Connect operational history and repeat isolation checks with valid collector credentials in the integrated service.
- [ ] After local safeguards pass, configure the tunnel for the chosen hostname. Verify signed-out privacy externally. Register through the real HTTPS origin, approve locally and verify both devices. Record whether a synchronized credential was used.
- [x] Verify desktop and 320 px phone layouts, landscape rotation, keyboard navigation, stale labels, history gaps and virtual passkey login in Playwright Chromium.
- [ ] Verify physical iPhone and Mac layouts and passkeys on the approved HTTPS origin.

**Exit evidence.** Capture sanitized route test results, actual device results, credential revocation and successful recovery. Verify the first release still collects while the tunnel is stopped.

**Rollback.** Disable the new tunnel route and connector if dedicated. Revoke affected sessions. Continue local collection and Slack. Do not change the SSH hostname or remove a shared tunnel.

## 5. Phase 3 | v0.3 maintenance and security

**Goal.** Show what actually ran, what failed and what the owner should inspect.

- [ ] Check all four timer names and execution identities against architecture section 7. Confirm automatic runs using service results and timestamps. Investigate the earlier scanner decoder error with private operational evidence.
- [x] Define a small [report contract](architecture.md#phase-3a-job-reports) with source, scheduled run ID, start and finish times, exit status, counts, error category and completeness. Store no raw log bodies.
- [ ] Install reviewed root-owned readers for allowlisted sources only. Keep helper paths fixed. Reject agent submissions to privileged routes.
- [x] Import retained summaries once per source and scheduled run. Verify restart reconciliation, conflicts, scanner warnings, unpatched findings and separate job states with isolated fixtures.
- [ ] Measure each job duration and configure grace periods. Verify live reconciliation for all four feeds.
- [x] Add SSH, UFW and Fail2ban checks for protected observations. Test service failures with fixtures. Never disable real SSH or firewall protection to perform a test.
- [x] Add swap and network trends with counter reset handling. Add sustained CPU and memory rules and recovery counters. Label periodic sample limitations.
- [x] Add fixture dashboard pages and daily report sections for security, affected packages, fix availability, service status and maintenance. Keep package details out of Slack.

- [ ] Connect verified readers and persistent incident history to the dashboard and delivery worker. Validate owner review and recovery outside fixtures.

**Exit evidence.** Show one verified automatic result per job or mark that integration pending. Test zero detections with a scanner error, a finding without a patch, a missed run, a delayed duplicate and a successful recovery. None may be silently converted to healthy.

**Rollback.** Disable only the new readers and their import schedules. Preserve original scan and audit jobs. Mark removed feeds disabled.

## 6. Phase 4 | v0.4 development workloads

**Goal.** Distinguish service problems, development account pressure and missing user telemetry.

**4B local evidence.** The [workload view](architecture.md#phase-4b-workloads) passed desktop and mobile browser checks. In the isolated replay, six host samples and three agent samples left the agent stale after three missed intervals. Two fresh low readings closed only the agent warning. A forged user recovery left SSH critical. A live timer pause and cross-scope socket rejection still need the receiver.

**4A local evidence.** The [agent collector and sender](architecture.md#phase-4a-agent-observations) have synthetic coverage for account and parent limits, PSI, OOM changes, selected workloads and separate credentials. Run `bash collectors/user/test.sh`. Live Linux checks, receiver authorization and rotation tests remain open.

- [ ] Read the effective cgroup path and current limits. Collect memory usage, high and maximum settings, swap, pressure and changes to out-of-memory counters. Display unlimited values explicitly.
- [ ] Read only expected user service and rootless Docker state under agent. Capture safe aliases, state and restart counts where available. Do not forward mounts, environment, command lines or developer files.
- [ ] Give the user collector a separate credential. Validate the user scope and rotate it without affecting privileged readers. Treat user reports as advisory even with a valid token.
- [ ] Install the user timer and verify behavior after logout and reboot. Document any dependency on the user manager before changing its configuration.
- [x] Build the workload view with host and agent timelines, effective limits and independent source ages. Show stale Docker status separately from confirmed Docker failure.
- [ ] Simulate a paused user collector in a disposable environment for three intervals. Confirm host samples continue, agent status becomes stale and a forged user recovery cannot clear a root incident.

**Exit evidence.** Record independent host and user sample counts, a rejected cross-scope request and a user-feed recovery. Avoid resource exhaustion experiments on the live VPS.

**Rollback.** Stop the new user timer and revoke its credential. Keep rootless Docker and existing development sessions running.

## 7. Phase 5 | v1.0 operational readiness

**Goal.** Demonstrate that history can be recovered and that a stopped monitor is detectable elsewhere.

- [ ] Select a private offsite destination, independent heartbeat receiver and separate alert path. Confirm operating cost, access controls, recovery key location and data sent to each service.
- [x] In isolated 5A tests with a temporary destination, create the 05:00 consistent backup, verify integrity and a known record, encrypt and transfer. Keep seven verified daily copies. Simulate a transfer failure and preserve the last usable copy.
- [x] In generated 5A tests, exercise the 05:30 job to build hourly rows and validate counts before pruning. Test exact retention boundaries, partial hours, failed aggregation and open incidents. Use generated history spanning more than a year.
- [ ] Validate the systemd timers on Linux and verify transfer to the selected independent mount. Confirm backup alert delivery once dispatch is connected.
- [ ] Restore a copy offline with notifications blocked. Check schema, counts, missing credentials, invalidated sessions and stale queue entries. Record the recovered timestamp and elapsed time against the 24-hour loss and 60-minute recovery targets.
- [x] Test the 5B sender against committed current host slots, failed writes, missed intervals and recovery using a loopback receiver. Provide a five-minute timer template.
- [ ] After live ingestion and provider selection, follow the [outage test](outage-test.md) to confirm the independent 15-minute alert and recovery. Use the [offline restore](offline-restore.md) and [rollback](rollback.md) runbooks for the owner rehearsals.
- [x] Run the [5C generated-data benchmark](capacity.md) for CPU, RSS, history query latency, SQLite size, WAL growth and encrypted backup size. Record the local baseline.
- [ ] Owner to complete the [release readiness checklist](release-readiness.md), including live Go CPU and RSS, history queries, collection duration, storage, backup and separate tunnel measurements against architecture section 8.
- [ ] Rehearse a failed release and rollback with a copy of the database. Review permissions, redaction, revoked credentials, unsupported inputs and public route isolation.
- [ ] Repeat the Mac and iPhone workflows after restoration. Document known limitations, deployed revision, recovery steps and any unresolved risks.

**Exit evidence.** A verified offsite restore, independent outage test, operational measurements, rollback rehearsal and owner review. A backup file alone is insufficient evidence.

**Rollback.** Pause a faulty pruning or backup job. Preserve verified archives and pre-migration copies. Revert the binary and matching database if needed. Keep the independent outage receiver active where possible.

## 8. Regression tests and evidence

Run the Go checks from the project root after introducing each applicable change. Use a temporary database and mock endpoints. Run browser checks after the frontend exists.

```bash
gofmt -l cmd internal
go vet ./...
go test -count=1 ./...
git diff --check
git diff --cached --check
```

Review any files printed by gofmt. A package reporting no test files has no behavioral coverage. Run targeted tests while editing, then the complete applicable checks before release. Store CI results for failed as well as successful runs.

| Test | Input or fault | Expected result | Requirements |
|---|---|---|---|
| T01 | Valid sample, duplicate, conflicting retry | One durable observation, conflicting retry rejected | BR-01, BR-02 |
| T02 | Disk 85, 87, 95, 96, missing, 89, 80 | Warning, escalation and recovery only | BR-03, BR-06 |
| T03 | Duplicate daily timer, restart and Slack timeout | One logical daily job, preserved retry evidence | BR-04, BR-05 |
| T04 | Expired invitation, pending credential, revocation | Access denied until correctly approved, revoked sessions denied | BR-07, BR-09 |
| T05 | Signed-out user, mobile chart gap, public ingestion request | Private data protected, gap visible to owner, ingestion inaccessible | BR-08, BR-10 |
| T06 | Scanner error, unavailable service, sustained host load | Separate warning, unknown status and one load alert | BR-11, BR-12, BR-13 |
| T07 | Stalled user timer and forged privileged report | Trusted collection unaffected and unauthorized write rejected | BR-14, BR-15 |
| T08 | Corrupt backup and failed deployment | Last verified copy preserved and matching release restored | BR-16, BR-18 |
| T09 | External check-in suppressed and resumed | Independent missed-heartbeat and recovery notifications | BR-17 |

### Original workstream mapping

| Original workstream | New delivery point |
|---|---|
| Infrastructure preparation | 1A inventory, 2 exposure, 3 scanner review and 5 offsite verification |
| Project foundation | 1A–1C Go and SQLite, 2 Astro embedding |
| Authentication | 2 enrollment, approval, sessions and recovery |
| Monitoring backend | 1C fixed host configuration and ingestion, 3–4 additional sources, 5 external check |
| Collectors | 1B host, 3 privileged reports, 4 agent |
| Slack notifications | 1D core delivery, 3–5 additional event categories |
| Frontend dashboard | 2 initial screens, 3 security and 4 development views |
| Deployment and verification | 1E initial service, 2 HTTPS, 5 release and restore rehearsal |

Multi-server registration remains deferred. A configured host ID replaces that administrative workflow for the single-VPS release. A general-purpose collector queue is also deferred. Use a bounded local retry and show missed slots. The Slack delivery queue remains durable from v0.1.

### Progress entry template

Copy this block into the project's progress log after each session. Record evidence without tokens, sensitive host details or raw logs.

```markdown
### YYYY-MM-DD | Release and task

- Revision and environment
- Requirements and tests covered
- Changes made
- Checks passed with measured results
- Checks failed or still pending
- Deployment state and rollback reference
- Next smallest action
```

**Next deliverable.** A reviewed metrics.sh with fixture tests and one comparison against local memory and disk readings. The first real Slack message, service installation and DNS change belong to later checkpoints.
