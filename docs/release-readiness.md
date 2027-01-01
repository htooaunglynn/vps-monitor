# v1.0 release readiness checklist

**Status — pending owner verification.** The local benchmark is complete. Host collection, ingestion and Slack dispatch have local test coverage. Live execution and delivery still need owner verification. The production dashboard uses SQLite. Device and host validation remain open. Keep the release pending until each applicable gate has evidence for the reviewed revision.

Record the revision, UTC window, environment, result, redacted evidence location and reviewer for each check. Keep operational details outside Git. Preserve failures and record the correction and retest.

## Candidate and regression checks

- [x] Run the [generated history benchmark](capacity.md) on the development machine. Confirm sample counts, ordered ranges, WAL growth, checkpoint results and encrypted archive size across three runs.
- [ ] Repeat the benchmark for the release candidate. Investigate changes in p95, CPU time, RSS or disk use under the same workload.
- [ ] Build from a clean reviewed checkout, including the embedded frontend. Verify the exact revision, trusted artifact provenance, dependency changes and staged contents. Exclude credentials, databases, generated fixtures and operational logs.
- [ ] Run the [README checks](../README.md#check-a-change) and retain results for [T01–T09](implementation-plan.md#8-regression-tests-and-evidence). Include duplicate and conflicting samples, incident transitions, delivery retries across restart, access denial, source isolation, backup failure and external recovery.
- [ ] Review the [installation gates](step-1e.md), systemd units, clock, paths, ownership, resource limits and existing schedules. Confirm local-only ingestion and administration, restricted credentials and a dedicated service identity. Preserve SSH, existing jobs, mail and unrelated sites.

## Owner measurements on the live VPS

Use the same revision and comparable windows. Record duration, sample count and workload. Collect observations passively. Never force a checkpoint, create pressure or interrupt a shared tunnel for a measurement.

| Check | Evidence to record | Target or decision |
|---|---|---|
| [ ] Idle Go process | User plus system CPU delta divided by elapsed time × 100, RSS samples in MiB | Below 1% of one core and 50 MiB RSS |
| [ ] Normal history use | Go CPU and RSS, successful read counts, p50/p95 for 1h, 24h and 7d, timeouts and gaps | Below 100 MiB RSS, correct rows within the two-second server read deadline |
| [ ] Host collector | Elapsed seconds per ordinary run and accepted slots over 24 hours | Under five seconds, at least 286 of 288 valid slots |
| [ ] Storage | Database bytes, WAL start/high/end over 24 hours, shared memory, free space and staging high point | Enough headroom for retention, backup staging, rollback and ordinary growth |
| [ ] Backup | Encrypted bytes, transfer duration, verified destination and seven-copy footprint | Last good archive survives a failed replacement |
| [ ] Tunnel separately | Connector CPU and RSS at idle and under comparable load, direct and tunneled request latency | Record overhead separately from Go. Review against available headroom and identify shared connector traffic |

## Owner operational acceptance

- [ ] Verify one disk warning attempt within 60 seconds of acceptance, escalation and recovery without duplicates, pending work across restart and one daily report by 08:05 Asia/Yangon. Use isolated fault fixtures for unsafe scenarios.
- [ ] Review [private access and device checks](step-2d.md) on Mac and iPhone. Verify expired invitations, revoked sessions, private responses, blocked public ingestion and visible gaps. Confirm trusted security and agent evidence remain separate.
- [ ] Approve the independent storage, key custody, heartbeat receiver and separate alert route. Check privacy, cost and credential rotation. Verify backup, failure alert, recovery and aggregation schedules.
- [ ] Complete an [offline restore](offline-restore.md) from independent storage. Confirm the known record, no stale grants or replayed messages, loss window at most 24 hours and recovery within 60 minutes of replacement access.
- [ ] Complete the [outage drill](outage-test.md) using only the test channel. Record the external critical alert at 15 minutes and recovery after the next accepted fresh check-in.
- [ ] Rehearse [rollback](rollback.md) with a failed candidate and matching database copy. Verify the previous release, retained evidence and post-restore device access.
- [ ] Record owner approval, reviewed revision, remaining risks, rollback reference and deployment decision. Record the actual deployed revision and post-deployment checks separately.
