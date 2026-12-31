# Monitor rollback

Use this procedure for a failed release or restore. Rehearse first on an isolated copy with outbound traffic blocked. The owner authorizes and performs live changes. Stop if the target, previous revision, credentials, schema compatibility or acceptable loss window is unclear.

## Decide the scope

| Failure | First action |
|---|---|
| New heartbeat sender or wrong receiver | Pause only the affected timer instance. Keep independent detection active and investigate missed check-ins. Revoke any exposed URL. |
| Backup or aggregation error | Pause pruning, then the affected backup job if unsafe. Preserve the last verified daily copy and failed staging evidence. |
| Failed startup, bad migration, access regression or duplicate dispatch | Isolate the affected monitor interfaces, block dispatch and follow the full rollback below. |

Record UTC start, trigger, installed revision, schema versions, service account, active unit instances and overrides, pending event counts, last committed slot and receiver acceptance. Use redacted evidence. Notify the operator monitoring the independent channel. Never send a substitute check-in during downtime.

## Rehearse and reverse a release

1. Identify the previous reviewed binary, embedded assets, configuration, unit files, overrides and matching database backup. Validate the trusted build attestation against the approved revision. Check the artifact manifest, ownership, available space and writable paths. Retain both releases. Never run developer-tree scripts as root.
2. In staging, deliberately point the candidate at an **isolated** incompatible database copy or invalid test configuration. Confirm startup or verification fails closed, no outbound calls occur and the known good copy remains intact. Restore the previous release in staging and complete the checks below before live work.
3. For cutover, pause only installed monitor timers and producers that could access changing state. Include all heartbeat instances during database replacement. Wait for in-flight oneshots to exit and stop the monitor worker and web listener. Confirm no active writers or delivery leases. Leave unrelated services, existing maintenance jobs, SSH, firewall, DNS and shared tunnels unchanged.
4. Retain the failed binary, config, units and complete stopped database tree including any WAL and sidecars in a separate private location. Record the reverse path. Never mix sidecars from different snapshots. Avoid overwriting the previous release or last verified backup.
5. Prefer current data when the previous binary has verified read/write compatibility on a disposable copy. Otherwise complete [offline restore](offline-restore.md), quantify the missing interval and require explicit acceptance before replacing active history. Keep newer records separately. Avoid in-place schema downgrades.
6. As administrator, install the matching reviewed files outside the checkout. Restore only prior unit definitions and overrides, retiring units introduced by the failed release. Restore the selected database as a complete private directory while stopped. Keep credentials and per-channel attempt files separate. Confirm vps-monitor ownership, 0700 state directories, 0600 databases and administrator control of executable paths. Revalidate unit files and run `sudo systemctl daemon-reload` after unit changes.

## Verify and resume

- With dispatch and public routes still blocked, use the matching version's verifier as the service identity. For 5A/5B use `vps-monitor db verify PRIVATE_DIR`. Compare revision, schema, known record, latest UTC slot, open incidents and held deliveries. Check secret provisioning, revocations and owner access. Reject anonymous private reads, obsolete sessions and cross-scope access. Confirm local-only ingestion where implemented.
- Start only the previously approved local components. Confirm two new committed host slots and no duplicate incident openings. Resume the appropriate heartbeat instance after fresh collection and confirm external acceptance and recovery. Reopen web access only after authentication checks. Resume dispatch only after reconciling provider receipts and invalidating stale queued work. Verify the next backup before resuming pruning.
- If any check fails, isolate the affected component again. Keep both data trees intact. Return to the saved pre-switch pair only if safe and approved, otherwise stay offline and escalate to the owner. Record the final revision, exposure interval, recovered slot, lost interval, unfinished work and independent receiver status. Retain rollback materials until owner sign-off.
