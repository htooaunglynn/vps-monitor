# Phase 5C generated history benchmark

On 2026-12-31 UTC the local history test used **3.61 MiB of SQLite storage** after checkpointing. One day of individual commits added **2.50 MiB of WAL** before truncation. The seven-day read returned 2,016 samples in **1.34 ms at p95**. These figures describe a single-host fixture on macOS. The [release checklist](release-readiness.md) tracks live service and tunnel evidence separately.

## Reproduce

From the repository root on macOS or Linux with Go and `/bin/ps`, run the following three times in separate processes.

```bash
GOMAXPROCS=2 go test -p 1 -count=1 -tags capacity -run '^TestCapacity$' -v ./internal/history
```

The [opt-in test](../internal/history/capacity_test.go) has no input paths, credentials or network destination. It uses temporary directories, a generated age identity and the existing v1 schema. The capacity build tag keeps the timed idle observation out of ordinary tests. Confirm that the named test actually ran and passed. Record the toolchain, SQLite version, architecture, revision and any local changes when comparing runs.

## Local results

Working tree based on `1998969` with uncommitted history code, Darwin arm64, Go 1.27.5, SQLite 3.54.1, GOMAXPROCS 2. Each figure below is the median of three independent runs. Each run warms up each query once, then times 50 serial reads through the Go SQLite driver. The p50 and p95 use the 25th and 48th sorted durations. The test checks every returned slot and row count.

| Workload | Rows per read | p50 (ms) | p95 (ms) | CPU time for 50 reads (ms) | RSS after reads (MiB) |
|---|---:|---:|---:|---:|---:|
| 1 hour raw | 12 | 0.075 | 0.218 | 6.73 | 21.19 |
| 24 hours raw | 288 | 0.282 | 0.338 | 16.04 | 22.84 |
| 7 days raw | 2,016 | 1.081 | 1.338 | 56.41 | 24.61 |
| 30 days hourly CPU | 720 | 0.766 | 0.809 | 39.62 | 24.72 |

The raw reads select timestamp, CPU, memory and root disk values for the dashboard's three ranges. The hourly read covers the 30 days immediately before the raw retention window. Timing includes SQL execution, row scans and validation. The current dashboard uses an in-memory feed, so authentication, web serving, JSON serialization, browser rendering and tunnel latency are outside this test.

| Process observation | Local result | [Architecture target](architecture.md#8-backup-capacity-and-recovery) |
|---|---:|---:|
| Idle CPU over three seconds with the database open | 0.003% of one core | Below 1% |
| Idle RSS after seeding | 20.94 MiB | Below 50 MiB |
| Highest median RSS among query batches | 24.72 MiB | Normal service below 100 MiB |
| RSS after encrypted backup | 33.64 MiB | Record separately |

The local samples fall below the numerical targets. The idle interval covers a quiet test process. The service still needs a representative observation window on the VPS. CPU is process user plus system time from getrusage. Divide by elapsed time for one-core utilization. Back-to-back queries can use more than one core across Go runtime threads. RSS comes from ps in KiB at phase end and can miss transient peaks.

## Storage and backup

One synthetic server produces 105,120 five-minute samples over 365 days. The existing aggregation code folds the oldest 335 days into 24,120 hourly rows across three metrics. The latest 30 days retain 8,640 raw rows. Only host metrics are populated. This excludes realistic incident, delivery, security, audit, agent, maintenance and companion database volumes.

| File measurement | Bytes | MiB |
|---|---:|---:|
| SQLite before the final day, checkpointed | 3,747,840 | 3.57 |
| SQLite after the final day, checkpointed | 3,780,608 | 3.61 |
| WAL after initial truncation | 0 | 0 |
| WAL peak and end after 288 commits | 2,624,472 | 2.50 |
| WAL after final truncation | 0 | 0 |
| One verified, encrypted tar.age archive | 3,602,984 | 3.44 |

All three runs produced identical file lengths. The final day uses one committed insert per slot with synchronous FULL and a 1,000-page automatic checkpoint threshold. The test samples WAL file length after each insert. Checkpoints use TRUNCATE only on the temporary database. Concurrent readers, other writers and checkpoint timing can materially change live WAL growth.

The 5A backup command took 48.41 ms elapsed and 38.21 ms CPU including snapshot verification, encryption and transfer to a local temporary destination. Seven archives at this size would occupy about 24.05 MiB. Allow separate room for snapshot staging, encrypted staging, an incoming replacement and growth. File lengths exclude filesystem overhead and shared memory. Measure actual offsite transfer and collection duration independently.
