# Baseline release gap review

**Historical assessment of the pre-integration checkout.** See the [current module status](../README.md#implementation-progress) and [rollout guide](optional-services.md) for changes since this review.

**v0.1 is ready for a controlled VM trial after artifact verification.** The local pipeline exists in `6e94f22`. Its release gates are still open. The test dashboard must stay private and separate from operational data.

## Coding priorities

### P0 · Before the first monitored day

The [collector](../collectors/system/metrics.sh), [Unix receiver](../internal/ingest/server.go), [SQLite writer](../internal/history/system.go), [delivery queue](../internal/history/delivery.go) and [commands](../internal/app/auth.go) are present. The [release check](../tests/release/check.py) exercises the staged binary with a temporary database, a mock notification socket and generated readings. Slack is disabled in that check. Separate tests exercise HTTP delivery against mocks.

The next gate is operational. Follow the [VM setup](../README.md#set-up-v01-on-an-arch-linux-vm) for the reviewed revision. Stop if CI, provenance verification, host preflight or service permissions fail. Record the 24-hour window and actual receipts before calling v0.1 complete.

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
- **Heartbeat dependency.** The [sender](../internal/history/heartbeat.go) requires a committed current five-minute system slot for the configured alias and root mount. The system receiver now writes these rows. Verify alias alignment, rollover, failed writes and recovery with the installed writer and an independent test receiver before enabling its timer.

## Coverage by business requirement

See the [requirements](business-requirements.md#4-functional-requirements) and [plan](implementation-plan.md#2-release-sequence-and-dependencies). “Isolated” means a runnable component has local evidence. “Fixture” means the operational evidence is generated, replayed or mocked. No row asserts live acceptance.

| ID | Current evidence | Missing for acceptance |
|---|---|---|
| BR-01 | Bash host collector and synthetic counter tests | Linux comparison and five-minute timer evidence |
| BR-02 | Transactional SQLite writer, migrations, duplicate, conflict and restart tests | 24-hour slot coverage and installed persistence |
| BR-03 | Disk warning, escalation, peak and recovery tested with isolated data | Verify installed delivery without creating real disk pressure |
| BR-04 | 08:00 Yangon report and per-date deduplication with mocks | Timer execution and actual receipt by 08:05 |
| BR-05 | Persistent queue, retry delays, failure inspection and mock delivery | Private destination checks and confirmed incident receipt |
| BR-06 | Status derives freshness from stored observations with a startup grace period | Observe real slot coverage and verify additional sources as enabled |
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
| BR-17 | Isolated HTTPS sender, timer template and loopback suppression tests | Installed writer, chosen receiver, separate alert path and observed recovery |
| BR-18 | Workflow and runbooks, isolated auth audit, [local benchmark](capacity.md) | Reproducible reviewed release, production audit, rollback and live measurements |

## Owner actions in dependency order

**Can prepare now.** Choose the private daily, incident and test destinations, exposure model and exact RP/origin, offsite location, recovery key custodian, independent receiver and separate alert route. Review data exposure and the zero-added-fee goal. Inventory existing schedules, job output formats, ordinary durations, available resources and account limits privately. Share sanitized formats and decisions only. No deployment, DNS edits or credential submission is needed for the next coding task.

| When the code is ready | Owner evidence |
|---|---|
| Before first install | Compare CPU sampling, memory and root bytes with the real host. Record units and timestamps privately. |
| During 1E | Follow the [installation gates](step-1e.md). Verify the approved commit and provenance, least privileges and timer behavior. Confirm labeled Slack receipt, at least 286 of 288 valid slots over 24 hours, first disk attempt within 60 seconds and one report by 08:05 Myanmar time. Use synthetic incidents for threshold tests. |
| After production web integration | Follow the [publication runbook](step-2d.md). Check external denials, HTTPS, physical Mac and iPhone enrollment, revocation and recovery. Verify local monitoring remains independent of the tunnel. |
| After protected and user integrations | Confirm one actual automatic result for each job, review the scanner error and grace periods, compare cgroup and rootless readings, verify credential rotation, logout and reboot behavior. Use a disposable environment for stalled and forged feeds. |
| After the integrated release candidate | Follow the [release checklist](release-readiness.md), [offline restore](offline-restore.md), [outage drill](outage-test.md) and [rollback](rollback.md). Record loss and recovery against 24 hours and 60 minutes, the 15-minute independent alert and recovery, VPS CPU/RSS, collection, query, storage and separate tunnel costs. Record the deployed revision and owner decision. |

## Verification for this review

The serial Go suite, Go vet and both collector fixture suites passed locally. T01–T03 have local tests with temporary storage and mock delivery. T04–T06 cover isolated components, T07 uses replay, T08 tests backup failure and T09 uses a mock receiver. No VM installation, public routing, live Slack delivery or independent recovery is confirmed.
