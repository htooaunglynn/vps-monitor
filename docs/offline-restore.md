# Offline restore drill

**Goal** — Recover the newest usable offsite snapshot and prove what it contains. Target at most 24 hours of lost observations and recovery within 60 minutes of access to a replacement host. Record both times in UTC. Keep the original archive and a prior good copy untouched.

## Prepare an isolated recovery machine

1. Record the incident cutoff, access time, reviewed revision and expected schema. Obtain the archive from the independent destination. Match its provenance against a trusted private release or backup record. Encryption alone does not authenticate the sender.
2. Use an offline, disposable machine with encrypted storage, sufficient free space, a matching verified binary, age, Python 3 and sqlite3. Disconnect networking before decryption. Leave all timers, listeners, tunnel, heartbeat and delivery workers disabled. Never mount the live data directory here.
3. Work as an ordinary recovery user. Retrieve the identity from separate custody on this machine only. Set `ARCHIVE`, `IDENTITY` and `BIN` to absolute file paths. Keep secret values out of arguments, output and history. Run in Bash and stop at any failure.

## Extract and verify

```bash
set -euo pipefail
umask 077
work=$(mktemp -d)
cd "$work"
mkdir restored
age --decrypt -i "$IDENTITY" -o snapshot.tar "$ARCHIVE"
python3 - <<'PY'
import shutil, tarfile
allowed = {"monitor.sqlite", "maintenance.sqlite", "auth-test.db", "auth.sqlite"}
seen = set()
with tarfile.open("snapshot.tar", "r:") as archive:
    for entry in archive:
        if entry.name not in allowed or entry.name in seen or not entry.isfile():
            raise SystemExit("unexpected archive member")
        seen.add(entry.name)
        with archive.extractfile(entry) as src, open("restored/" + entry.name, "xb") as dst:
            shutil.copyfileobj(src, dst)
if "monitor.sqlite" not in seen:
    raise SystemExit("missing history")
PY
"$BIN" db verify "$work/restored"
sqlite3 -readonly restored/monitor.sqlite <<'SQL'
.bail on
PRAGMA user_version;
SELECT jobs, auth FROM settings WHERE id=1;
SELECT count(*), datetime(max(slot_utc),'unixepoch') FROM metric_snapshots
 WHERE source='system' AND mount='/';
SELECT metric, count(*), sum(samples) FROM metric_hourly GROUP BY metric;
SELECT count(*) FROM alerts WHERE resolved_at IS NULL;
SELECT state, count(*) FROM notification_logs GROUP BY state;
SQL
```

Check the expected file set against the flags and independent inventory. Compare counts and a known host slot and its CPU, memory and disk values against a trusted checkpoint privately. Check the corresponding maintenance and audit counts where present. An empty, unexpected, future or unverifiable timeline fails the drill. Compute the loss window from the incident cutoff to the latest confirmed pre-incident host slot, allowing for five-minute slot precision. If a check fails, quarantine this workspace, start fresh with the previous verified archive and record the larger loss.

## Reconcile before reuse

Keep the verified extraction unchanged. Work only on a disposable copy with egress blocked. The following applies to the current v1 schema and deliberately holds every unsent event for review.

```bash
cp -R restored candidate
sqlite3 -bail candidate/monitor.sqlite <<'SQL'
BEGIN IMMEDIATE;
UPDATE settings SET verified_day=NULL;
UPDATE notification_logs SET state='held' WHERE state!='sent';
COMMIT;
SQL
for auth in candidate/auth-test.db candidate/auth.sqlite; do
  [[ -f "$auth" ]] || continue
  sqlite3 -bail "$auth" <<'SQL'
BEGIN IMMEDIATE;
DELETE FROM sessions;
DELETE FROM auth_invitations;
DELETE FROM auth_challenges;
UPDATE passkeys SET state='revoked' WHERE state IN ('approved','pending');
COMMIT;
SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM auth_invitations)
 + (SELECT count(*) FROM auth_challenges)
 + (SELECT count(*) FROM passkeys WHERE state IN ('approved','pending'));
SQL
done
"$BIN" db verify "$work/candidate"
```

Require zero remaining authentication grants. The test auth database is for isolated drills only. For other schemas use the matching reviewed recovery procedure. Reconcile each held event by event key with external receipts and current incident state. Keep uncertain or obsolete events suppressed. Require a worker that excludes held records before enabling delivery. Preserve unresolved incidents.

Inventory credentials separately. The archive supplies neither private age identities nor channel URLs, collector tokens, delivery secrets or tunnel credentials. Replace compromised credentials, verify the stored public recipient and plan local owner re-enrollment. Never copy recovery identities to the VPS. Leave the heartbeat off until a **new** post-cutover slot is committed.

Record elapsed time through successful offline checks, recovered UTC slot, gaps, counts, held work, missing dependencies and pass/fail against both objectives. Report actual service recovery time separately. A drill ends here. Dispose of the decrypted workspace through the recovery machine's encrypted-storage lifecycle. For authorized cutover use the [rollback checks](rollback.md) and retain a reverse path.
