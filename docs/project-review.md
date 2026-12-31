# Release gap review · 31 December 2026

**Hold deployment and publication.** The earliest incomplete release is v0.1. There is no working path from a host reading to a committed measurement, disk decision and Slack delivery. The dashboard, agent collector and recovery utilities are useful independent components. None can supply the missing host writer.

This review covers the working tree based on `1998969`, including untracked source. At inspection Git listed 10 tracked files, 70 untracked files and no staged changes. A checkout of that commit excludes the new packages, browser app, tests and workflow. Review the intended files and build a clean candidate before using any CI result as release evidence.

## Coding priorities

### P0 · Before the first monitored day

1. **1B · Produce a host observation.** Add the missing `collectors/system/metrics.sh` and fixture suite for the [measurement contract](architecture.md#4-measurement-contract). Check CPU deltas, guest and idle treatment, byte units, root capacity and UTC identity. Cover resets, missing values, malformed disk data and errors with empty stdout. The [release workflow](../.github/workflows/build.yml) requires this file at both syntax check and packaging.
2. **1C · Accept and persist it.** Implement validated configuration, safe structured diagnostics, the collector transport and a separate scoped Unix receiver with peer and token checks. Add ordered migrations from the [5A schema](../internal/history/store.go). Store actual observation and receipt times alongside the UTC slot. Define duplicate, conflict and late-history behavior. Use one transaction for reading, incident and pending delivery. Prove rollback and restart with temporary databases.
3. **1C · Implement disk and freshness rules.** [Host replay](../internal/monitor/rules.go) evaluates CPU and memory. Disk fields alone do not trigger incidents. Test 85, 87, 95, 96, missing, 89, 80 percent for one warning, one escalation and one closure. Also test direct critical, retained peak, exact recovery, restart, no-data grace and a 15-minute gap. Preserve the last accepted observation and unresolved work.
4. **1D · Deliver messages.** Extend the outbox with per-destination keys, leases, attempts, due times and safe failure states. Send only after commit. Exercise 429, timeout, permanent failure, restart and manual retry against mocks. Respect held restore events. Build the once-per-Yangon-date report from durable history, including age, disk latest and peak, gaps and open incidents. Include enabled security and backup sections. [Daily](../internal/monitor/report.go) currently renders a preview. Backup failure events are queued locally with no dispatcher.
5. **1E · Make the release executable.** The [CLI](../internal/app/auth.go) handles db maintenance, heartbeat, job import and auth-test. The [service](../deploy/systemd/system/vps-monitor.service), [collector](../deploy/systemd/system/vps-monitor-collect.service) and [report](../deploy/systemd/system/vps-monitor-report.service) invoke unsupported top-level commands. Implement serve, collect, report, readiness notification, bounded shutdown, doctor, status, migrations and delivery inspection/retry. Align the installer, unit arguments, database initialization and release manifest. Add a clean-build test that runs the actual commands against isolated storage and mock endpoints. Rejecting an unknown command does not prove any required command works.

**First handoff to the owner:** after 1B, compare the reviewed standalone script with Linux counters as an ordinary account. Wait for the entire P0 path and T01–T03 before installing a service or enabling notifications.

### P1 · Before exposing or relying on the later releases

| Release | Required engineering and acceptance test |
|---|---|
| v0.2 | Wire production WebAuthn configuration, production storage, local administrator peer checks and authenticated SQLite readers. Keep test mode isolated. Verify recovery, revoked sessions and valid-but-wrong-scope credentials on integrated routes. Repeat T04–T05. |
| v0.3 | Supply reviewed read-only adapters for the four existing jobs and service/security signals. Schedule import and reconciliation. Persist results, review actions, incidents, swap and interface-specific network counters. Connect dashboard and delivery. Exercise stale, overdue, partial and recovery paths in T06. |
| v0.4 | Implement the users receiver, credential lifecycle, persistent agent history, user timer and installation contract. Map nested pressure and Docker fields into the dashboard view. Separate confirmed Docker inactivity from unknown connectivity. Run T07 through the real local receiver. |
| v1.0 | Explicitly enroll every enabled store in backup, verification and retention. Handle schema upgrades and production auth recovery. Exercise backup alert dispatch and heartbeat with the actual writer. Verify T08–T09 in isolation before the owner drills. |

### Integration risks that can survive a passing unit suite

- **Missing backup coverage.** [Initialization](../internal/history/store.go) freezes the jobs and auth flags according to files present on day one. [Backup](../internal/history/backup.go) and [pruning](../internal/history/retention.go) use that list. If job import starts later, a successful archive can omit its database. The only auth filename is auth-test.db. Add an explicit inventory and a test that enables a store after initialization, restores a known row and fails closed when a required store disappears.
- **Agent access conflict.** The [1E layout](step-1e.md) deliberately denies agent access to the service socket and private configuration directory. The [agent sender](../collectors/user/send.sh) expects to reach that socket and a credential under that directory. Design a narrowly scoped agent path or equivalent permissions for v0.4. Preserve denial of system credentials, service storage and control access. A successful shell fixture cannot establish peer isolation.
- **False confidence from the test dashboard.** [Server wiring](../internal/app/auth.go) initializes an empty feed or a startup fixture, and notifications always return an empty list. [Dashboard reads](../internal/app/dashboard.go) never query the operational stores. [WebAuthn](../internal/auth/store.go) fixes the RP ID to monitor.test. Do not tunnel auth-test or use its keys for production.
- **Heartbeat dependency.** The [sender](../internal/history/heartbeat.go) requires a committed current five-minute system slot for the configured alias and root mount. Only tests currently insert such rows. Enabling its timer now would withhold check-ins. Verify alias alignment, rollover, failed writes and recovery after the real writer is present.

## Coverage by business requirement

See the [requirements](business-requirements.md#4-functional-requirements) and [plan](implementation-plan.md#2-release-sequence-and-dependencies). “Isolated” means a runnable component has local evidence. “Fixture” means the operational evidence is generated, replayed or mocked. No row asserts live acceptance.

| ID | Current evidence | Missing for acceptance |
|---|---|---|
| BR-01 | Missing host collector. A separate user collector exists. | Validated five-minute host collection and Linux comparison |
| BR-02 | Isolated SQLite schema, generated rows and retention | Durable host writer, migrations, idempotence, conflict and restart tests |
| BR-03 | Missing disk incident engine | Exact thresholds, escalation, peak and recovery across restart |
| BR-04 | Fixture daily preview | Complete scheduled report and real incident delivery path |
| BR-05 | Isolated backup outbox records | Dispatcher, retries, inspection and restart handling |
| BR-06 | Fixture freshness and gap handling | Accepted-time tracking, first-sample grace, enabled-source completeness and persistent stale state or derivation |
| BR-07 | Isolated WebAuthn enrollment, approval and denial | Approved RP/origin, production credentials and local approval boundary |
| BR-08 | Embedded Astro UI, fixture charts and Chromium checks | Operational metrics, incidents and delivery reads, physical devices |
| BR-09 | Isolated revocation, sessions, audit and recovery | Production admin channel, recovery and revocation rehearsal |
| BR-10 | Isolated loopback allowlist and publication runbook | Integrated route separation, HTTPS and external signed-out verification |
| BR-11 | [One-shot importer](../internal/maintenance/import.go) persists validated job summaries. Dashboard uses fixtures. | Real summary producers, measured deadlines, scheduling and live reconciliation |
| BR-12 | Fixture SSH, UFW and Fail2ban rules | Trusted readers, security statistics and durable incident transitions |
| BR-13 | Fixture load streaks, swap and network rates | Real counters, interface identity, persistence and delivered warnings |
| BR-14 | [Agent script](../collectors/user/metrics.sh) reads cgroups. Pressure rules replay fixtures. | Authorized ingestion, history, effective-limit comparison and trusted review |
| BR-15 | Selected user service and container collection, fixture display | Timer, independently aged readings and confirmed Docker warning/recovery. The [agent rules](../internal/monitor/workloads.go) only open memory warnings. |
| BR-16 | Isolated verified snapshots, age transfer, seven-copy rotation, aggregation and pruning | Complete store coverage, delivered failure alerts and independent restore |
| BR-17 | Isolated HTTPS sender, timer template and loopback suppression tests | Trusted writer, chosen receiver, separate alert path and observed recovery |
| BR-18 | Workflow and runbooks, isolated auth audit, [local benchmark](capacity.md) | Reproducible reviewed release, production audit, rollback and live measurements |

## Owner actions in dependency order

**Can prepare now.** Choose the private daily, incident and test destinations, exposure model and exact RP/origin, offsite location, recovery key custodian, independent receiver and separate alert route. Review data exposure and the zero-added-fee goal. Inventory existing schedules, job output formats, ordinary durations, available resources and account limits privately. Share sanitized formats and decisions only. No deployment, DNS edits or credential submission is needed for the next coding task.

| When the code is ready | Owner evidence |
|---|---|
| After 1B | Compare CPU sampling, memory and root bytes with the real host. Record units and timestamps privately. |
| After 1C–1E | Follow the [installation gates](step-1e.md). Verify the approved commit and provenance, least privileges and timer behavior. Confirm labeled Slack receipt, at least 286 of 288 valid slots over 24 hours, first disk attempt within 60 seconds and one report by 08:05 Myanmar time. Use synthetic incidents for threshold tests. |
| After production web integration | Follow the [publication runbook](step-2d.md). Check external denials, HTTPS, physical Mac and iPhone enrollment, revocation and recovery. Verify local monitoring remains independent of the tunnel. |
| After protected and user integrations | Confirm one actual automatic result for each job, review the scanner error and grace periods, compare cgroup and rootless readings, verify credential rotation, logout and reboot behavior. Use a disposable environment for stalled and forged feeds. |
| After the integrated release candidate | Follow the [release checklist](release-readiness.md), [offline restore](offline-restore.md), [outage drill](outage-test.md) and [rollback](rollback.md). Record loss and recovery against 24 hours and 60 minutes, the 15-minute independent alert and recovery, VPS CPU/RSS, collection, query, storage and separate tunnel costs. Record the deployed revision and owner decision. |

## Verification for this review

Passed locally on the working tree: agent shell syntax and fixture suite, Astro check and build, Go vet, the serial Go suite with loopback enabled, and all ten Playwright Chromium tests. Formatting and tracked diff checks were clean. These tests cover isolated components and synthetic browser flows. T01–T03 still lack the operational pipeline. T04–T06 have isolated coverage. T07 has replay coverage. T08 has backup failure tests and T09 has a mock receiver. Linux packaging, live notification, deployment, public exposure and independent recovery were not exercised.
