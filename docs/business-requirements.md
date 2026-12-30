# VPS Monitor | Business requirements

**Owner** Htoo Aung Lynn · **Revision** 1.0 · **Date** 30 December 2026 · **Status** Proposed product baseline

[System architecture](architecture.md) · [Implementation plan](implementation-plan.md)

## 1. Purpose and decision

Htoo runs development tools on one small Arch Linux VPS. When an AI coding session stops responding, the first questions are practical. Is the machine reachable? Is the whole machine short of memory? Has only the development account reached its limit? When was the last successful check?

Today, answering those questions depends on SSH and several commands. SSH itself may be slow during resource pressure. A later snapshot can look normal even after a serious event. The project should keep a small history, report the last reliable observation and tell the owner when evidence is missing.

The first release answers a narrower question. How are CPU, memory and the root filesystem doing, and does the disk need attention? It runs locally without a public website. Later releases add mobile access, maintenance evidence, development workload details and independent outage detection.

**Example of success.** At 07:55 the disk reaches 87%. The owner receives one warning, sees the same incident in the 08:00 summary and gets one recovery message after space is freed. No job deletes files. If samples stop instead, the incident stays open and its age is visible.

## 2. People, scope and constraints

| Role | Needs | Authority |
|---|---|---|
| Owner on iPhone or Mac | A short summary, trend and next check | View private data and end a session |
| Owner administering the VPS | Control credentials, installation and recovery | Use a protected local CLI and existing administrative access |
| Developer using agent | Build and test without affecting real data | Work in the repository and isolated fixtures |
| Monitoring service | Collect ordinary metrics, persist results and notify | Use its own data directory and scoped credentials |
| Scheduled privileged jobs | Report selected protected results | Read specifically approved sources and submit only the designated report |

There is one human owner. Linux accounts separate permissions. There are no customer accounts, billing, public status pages or team roles. One server is in scope. A stable server identifier leaves room to move the monitor later.

The cost target is **zero additional monthly software fees**. Existing VPS and domain expenses are excluded. Review any paid plan, storage, traffic or alerting dependency before adopting it. Prefer a native executable, local storage and short scheduled collectors. Keep the current DNS provider, website, email and SSH arrangements intact.

### Explicit exclusions

- No web shell, arbitrary commands, package upgrades, automatic restarts, malware removal, Docker controls or automatic disk cleanup.
- No source code, terminal history, AI prompts, private keys, complete logs, process arguments or environment dumps in telemetry.
- No second scan or audit when an existing scheduled job already produces a result.
- No public collector endpoint or remote administration API. No password fallback or public account creation.
- No assurance that a silent VPS is healthy. A same-host monitor cannot independently confirm its own availability.

## 3. Outcomes and measures

These are proposed acceptance targets. Record real results before claiming success.

| Outcome | How to measure | Target |
|---|---|---|
| Reliable collection | Count unique five-minute slots with a valid system sample over a normal 24-hour trial | At least 286 of 288, with missing slots identified |
| Timely disk warning | Measure from accepted threshold crossing to first delivery attempt while Slack is available | Within 60 seconds of acceptance, plus up to one collection interval before detection |
| Low noise | Replay 12 high readings, restart the service midway and then recover | One logical opening and one recovery unless severity escalates |
| Useful morning report | Inspect receipt and content on a normal day | One report for the local date by 08:05 Myanmar time |
| Honest history | Suppress three scheduled readings in a test | A gap and stale status at 15 minutes, never a fabricated zero |
| Private by default | Test a signed-out browser, expired session and wrong collector role | No private data or administrative action available |
| Recovery readiness | Restore an isolated copy from outside the VPS | Proposed loss window at most 24 hours and recovery within 60 minutes of access to a replacement host |

A delivery attempt, provider acceptance and a human reading a message are different events. Measure provider acceptance separately. The service cannot prove a message was read.

## 4. Functional requirements

The release column gives the first release expected to satisfy each requirement. Each row has a testable outcome. Later versions retain earlier behavior.

| ID | Release | Required behavior | Acceptance example |
|---|---|---|---|
| BR-01 | v0.1 | Collect CPU, memory and root disk every five minutes with time, host and units | Compare a real record with local tools and reject invalid values |
| BR-02 | v0.1 | Preserve detailed history in SQLite across restarts | Duplicate submission produces one row and no extra notification |
| BR-03 | v0.1 | Evaluate disk usage, escalation and recovery | Replay the sequence in section 5 and compare transitions |
| BR-04 | v0.1 | Send a daily Slack report and incident messages | Report includes measurement age, coverage and open incidents |
| BR-05 | v0.1 | Survive temporary notification failure | Pending work survives restart. After five attempts, only unresolved critical alerts retry hourly. Permanent configuration errors stop retries. Queuing a critical message skips any unsent warning for that incident. |
| BR-06 | v0.1 | Distinguish missing, invalid and current data | A failed collector never overwrites the last reliable observation |
| BR-07 | v0.2 | Restrict access to manually approved passkeys | Pending, expired and revoked credentials fail login |
| BR-08 | v0.2 | Provide a responsive dashboard and historical charts | Owner checks 1 hour, 24 hours and 7 days on both target devices |
| BR-09 | v0.2 | Provide secure session and account recovery | Logout, forced logout and owner recovery work without a password |
| BR-10 | v0.2 | Publish only approved web routes over HTTPS | Public requests cannot reach ingestion, secrets or CLI operations |
| BR-11 | v0.3 | Show maintenance runs, scanner quality and vulnerability results separately | A scan with a decoder error and zero detections displays a warning |
| BR-12 | v0.3 | Monitor selected system services and security signals | A confirmed service failure opens an incident and an unavailable check shows unknown |
| BR-13 | v0.3 | Warn about sustained CPU and memory load and show swap and network trends | Three qualifying samples trigger once, while a single spike does not |
| BR-14 | v0.4 | Separate development account pressure from host pressure | Show the effective account limit, usage and pressure alongside host availability |
| BR-15 | v0.4 | Show rootless Docker and selected user services with source age | Loss of the user collector leaves trusted host and security results unchanged |
| BR-16 | v1.0 | Maintain bounded history and verified backups | Restore a known record, test retention boundaries and preserve open incidents |
| BR-17 | v1.0 | Alert independently when the monitoring path stops reporting | Suppress the test heartbeat and observe an external alert and recovery |
| BR-18 | v1.0 | Provide an auditable release and recovery process | Identify deployed revision, roll back safely and review redacted administrative events |

## 5. Business rules and worked examples

### Disk incident

Use the unrounded percentage for the root mount. The supplied warning and critical boundaries are strict. The lower recovery boundary is a proposed choice to prevent repeated messages near 85%.

| Time in Myanmar | Disk | Decision | Slack incident message |
|---|---:|---|---|
| 07:50 | 85% | No active incident | None |
| 07:55 | 87% | Open warning | Warning |
| 08:00 | 95% | Keep warning | None, daily summary is separate |
| 08:05 | 96% | Escalate same incident | Critical |
| 08:10 | Missing | Keep last confirmed severity | No recovery |
| 08:15 | 89% | Retain peak severity until resolved | None |
| 08:20 | 80% | Close incident | Recovery |

A first reading above 95% creates one critical incident directly. For an open incident, readings above 80% keep it open. Show both current usage and peak severity so the owner understands why it remains open. A new breach after closure starts a new incident.

### Freshness and health

- Use the collection time of the latest accepted observation. Retried, delayed or duplicate records cannot make an old reading current.
- A five-minute source becomes stale at 15 minutes. Before the first reading, display “Waiting for first sample”. After the grace period show “No data”. A separate heartbeat cannot make an individual metric fresh.
- Calculate health from enabled checks only. Show the most severe open incident and a separate completeness indicator. Without a confirmed incident, missing required evidence produces “Unknown”. Show “Healthy” only when every required check is fresh and clear.
- For scheduled jobs, show the last scheduled time, actual start, finish, outcome and next expected run. An enabled timer alone proves no successful run. Label overdue results separately from confirmed failures.
- The daily report covers the previous 24 hours ending at 08:00 Asia/Yangon. Show latest usage, peak values, valid sample count, gaps, environment label and unresolved alerts. Add security and backup sections only after enabling those modules.

### Additional alert policy

| Signal | Trigger | Recovery evidence |
|---|---|---|
| CPU or memory | Warning after three consecutive five-minute readings above 90% | Proposed two consecutive readings at or below 85% |
| SSH or UFW | Critical on confirmed inactive state | Trusted active state |
| Fail2ban or expected rootless Docker | Warning on confirmed inactive state | Fresh active state from the same source |
| Malware, scanner error | Critical on detection, separate warning on execution or decoding errors | Owner review and a subsequent complete clean scan for detection, successful scan for error |
| Security fixes or job failure | Warning when fixes are reported or job fails | New successful authoritative report for that condition |
| Agent memory | Proposed warning after three readings at or above 90% of a finite limit, or new out-of-memory kill event | Two fresh readings below 85% without another event, or owner review if limit unavailable |
| Backup failure | Critical on failed backup or verification | Next verified backup |
| Missing external heartbeat | Critical after 15 minutes without a successful check-in | Next accepted external check-in |

Missing readings break consecutive counters. An agent result cannot close a privileged incident. A completed audit with no available fix can still show affected packages.

## 6. Owner journeys

### Morning review

1. Open the daily channel. Read status, latest time, coverage and open warnings.
2. If the report is absent, check the independent monitor once available. A missing report may also mean Slack delivery failed.
3. For a warning, inspect the trend and source age. Use the existing administrative channel for corrective work.
4. Verify the next observation and recovery. If the underlying check is missing, investigate its timer before assuming recovery.

### Development session becomes unresponsive

Compare the host and development account at the same time. If the host has free memory but the account is near its limit, inspect account pressure and recent kill events. If both are stale, treat the cause as unknown. Preserve the last good timestamps. The dashboard should never declare a specific process responsible from aggregate data alone.

### Add, lose or replace a credential

The administrator creates a single-use five-minute invitation locally. The owner registers at the chosen HTTPS origin. The new credential remains pending until the administrator confirms it locally. Approval is per credential, which may be synchronized between devices. If a device is lost, revoke affected credentials, close active sessions and enroll again through verified administrative access. No Slack link can approve a credential.

## 7. Data handling and service boundaries

Keep deployment details, package inventories, logs and real findings private. Slack receives an alias, severity, event time, safe summary and suggested check. It should never receive invitations, private keys, webhooks, raw audit output or full addresses. The tunnel introduces an additional web traffic provider. The future external check receives only a minimal signal. Select the offsite backup location and encryption key custodian before sending data.

Retain raw measurements for 30 days, hourly summaries for 365 days, closed incidents and security, maintenance and audit records for 365 days, delivery history for 90 days and seven verified daily backups. Preserve unresolved work. Deleting expired history does not remove independent Slack copies or backups immediately.

## 8. Decisions still open

| Decision | Proposed default | Needed before |
|---|---|---|
| Slack routing | Separate daily and alert destinations with a test destination for development | First real delivery |
| Public login exposure | Cloudflare Tunnel to a restricted web listener. A private VPN remains an option | Passkey registration on the final domain |
| Maintenance deadlines | Measure ordinary duration for each job, then add a grace period | Enabling overdue alerts |
| Development pressure | Validate thresholds against typical builds and actual account limits | Enabling workload warnings |
| Offsite destination and heartbeat provider | Prefer independent services within budget, review privacy and reliability | v1.0 sign-off |

The owner accepts a release when its linked scenarios pass and remaining limitations are documented. A mock delivery, local browser test or sample report alone cannot establish live operation.
