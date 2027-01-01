# Step 1E administrator runbook

**Live verification pending.** Require reviewed code, passing isolated T01–T03 tests and a successful [manual build](../.github/workflows/build.yml) for the exact reviewed revision. Before attestation the workflow checks binary metadata, unit definitions and archive contents, then exercises the [command contract](architecture.md#step-1e-command-contract) using fixtures and a mock readiness socket. The owner still needs to verify provenance, permissions, timers and delivery on the target host.

Use a separate trusted administrator login on the VPS, outside the development tree. Run blocks individually in the same Bash session. Stop on errors or unexpected output. Keep evidence private and redact operational details. Never run the application or collector as root. The optional [first-install command](../README.md#one-command-installation) runs only the verified installer with administrative privileges. No package installation, tunnel, user manager changes or maintenance jobs are needed here.

## 1. Check the host and source without sudo

Check for Linux x86_64, synchronized time, adequate resources and the required commands. Compare system schedules with the developer's separately recorded user timer inventory and effective memory limits. Record the date. Defer deployment under pressure.

```bash
set -euo pipefail
umask 077
date -u
test "$(uname -sm)" = 'Linux x86_64'
timedatectl status
uptime
free -h
df -h /
systemctl list-timers --all
systemctl list-unit-files 'vps-monitor*'
for tool in gh jq bash df openssl systemd-analyze tar sha256sum; do command -v "$tool"; done
systemd-analyze calendar --iterations=3 '*-*-* *:00/5:00 UTC'
systemd-analyze calendar --iterations=2 '*-*-* 08:00:00 Asia/Yangon'
```

Review the full main commit including workflow, pinned actions, dependencies, collector and every helper. This bundle assumes a standalone executable Bash collector, a pure Go build and no additional runtime assets. Dispatch **Build reviewed VPS Monitor release** on main with its full SHA and intended version tag. Require a successful, non-skipped GitHub-hosted job. Obtain the expected SHA independently from review and the numeric run ID from Actions. Use a trusted gh login with read access and [artifact attestation support](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations).

```bash
repo=htooaunglynn/vps-monitor
read -rp 'Reviewed full SHA: ' rev
read -rp 'Successful Actions run ID: ' run
[[ $rev =~ ^[a-f0-9]{40}([a-f0-9]{24})?$ && $run =~ ^[0-9]+$ ]] || exit 1
stage=$(mktemp -d /var/tmp/vps-monitor.XXXXXXXX)
cd "$stage"
archive=vps-monitor-linux-amd64.tar.gz
gh run download "$run" -R "$repo" -n "vps-monitor-linux-amd64-$rev"
gh attestation verify "$archive" -R "$repo" --deny-self-hosted-runners \
  --signer-workflow "$repo/.github/workflows/build.yml" \
  --source-ref refs/heads/main --source-digest "$rev" --format json > provenance.json
# Builds after RC.3 also include the generated installer.
gh attestation verify get.sh -R "$repo" --deny-self-hosted-runners \
  --signer-workflow "$repo/.github/workflows/build.yml" \
  --source-ref refs/heads/main --source-digest "$rev"
sha256sum "$archive"
tar -tvzf "$archive"
```

[Verification options](https://cli.github.com/manual/gh_attestation_verify) bind the archive to the repository, workflow and reviewed source. Stop if unavailable or unsuccessful. A matching checksum alone is insufficient. Expect only the directory and twenty-six regular files below, without links, nested paths or extra entries. Retain the verified archive, SHA, digest, run ID and provenance in private release records outside temporary storage.

```bash
mkdir release
tar -xzf "$archive" --no-same-owner -C release
cd release
test "$(cat REVISION)" = "$rev"
units=(vps-monitor.service vps-monitor-{collect,report}.{service,timer})
timers=(vps-monitor-collect.timer vps-monitor-report.timer)
jobs=(vps-monitor-collect.service vps-monitor-report.service)
# Review later phase templates separately. Do not install them with phase 1E.
later=(vps-monitor-{backup,prune,heartbeat@,agent,reconcile}.{service,timer}
       vps-monitor-{dashboard,users}.service agent-metrics.sh send.sh memory.jq agent.example.json)
for f in REVISION install.sh vps-monitor metrics.sh config.example.toml "${units[@]}" "${later[@]}"; do
  test -f "$f"
  test ! -L "$f"
done
bash -n metrics.sh
lib=/usr/local/lib/vps-monitor
etc=/etc/vps-monitor
data=/var/lib/vps-monitor
sys=/etc/systemd/system
config=$etc/config.toml
bin=$lib/vps-monitor
```

Compare the extracted text files with the review. Inspect parent ownership, ACLs, existing unit overrides and symlinks. Require administrator-controlled parents and a private staging directory inaccessible to agent. For first install require no existing account, group, monitor units, runtime directory or destination paths. If replacing a release, use section 2 first.

```bash
namei -l /usr/local/lib /etc /var/lib "$sys" "$stage"
getent passwd vps-monitor || true
getent group vps-monitor || true
sudo ls -ld "$lib" "$etc" "$data" /run/vps-monitor || true
```

Privileged ls only inspects protected paths. Confirm any errors mean absent paths.

## 2. Existing installation only

Skip this section on first install. Require the same layout, identity, units and compatible configuration. Record current revision, timer enablement, ownership and pending deliveries. Use section 5's stop block first. Confirm all writers have exited. Never copy a live SQLite tree this way.

```bash
save=$(sudo mktemp -d /var/lib/vps-monitor-rollback.XXXXXXXX)
printf 'Private rollback directory %s\n' "$save"
sudo mkdir "$save/units"
sudo cp -a "$lib" "$save/lib"
sudo cp -a "$etc" "$save/etc"
sudo cp -a "$data" "$save/data"
for unit in "${units[@]}"; do sudo cp -a "$sys/$unit" "$save/units/"; done
```

Privileged mktemp reserves a root-only directory outside service storage. mkdir adds a unit archive. Each cp preserves ownership and modes for the previous executable tree, secrets, stopped database including sidecars and unit files. Protect this copy as production data. Record its path. Before any schema change, rehearse restoration on an isolated copy with outbound traffic blocked. Require integrity, schema, known record and queue checks using the reviewed release's database verification tools. Stop if unavailable. Never test against live storage.

## 3. Install reviewed files

**First install only.** useradd creates the system identity and matching private group without a home or login shell. The first install command creates a root-controlled config directory traversable by that group. The second creates private service-owned storage. The third copies the example as group-readable configuration. The privileged shell generates a random system token locally and writes it to a new protected file without displaying it. chgrp selects the service group and chmod grants it read access. Never repeat it on upgrade.

```bash
sudo useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/bin/nologin vps-monitor
sudo install -d -o root -g vps-monitor -m 0750 "$etc"
sudo install -d -o vps-monitor -g vps-monitor -m 0700 "$data"
sudo install -o root -g vps-monitor -m 0640 config.example.toml "$config"
sudo sh -c 'set -eC; umask 027; openssl rand -hex 32 > /etc/vps-monitor/system.token; chgrp vps-monitor /etc/vps-monitor/system.token; chmod 0640 /etc/vps-monitor/system.token'
sudoedit "$config"
```

sudoedit replaces the protected TOML with your edits. Choose the server alias and confirm Slack is disabled. Keep the supplied paths and schedule. On upgrade, compare settings privately and preserve existing secrets. A previously enabled dispatcher may send pending work on startup.

**All installs.** The directory command creates root-controlled executable paths. The next two install the binary and standalone collector. The loop copies only the five reviewed unit definitions. No application code runs during these copies.

```bash
sudo install -d -o root -g root -m 0755 "$lib" "$lib/collectors"
sudo install -o root -g root -m 0755 vps-monitor "$bin"
sudo install -o root -g root -m 0755 metrics.sh "$lib/collectors/metrics.sh"
for unit in "${units[@]}"; do sudo install -o root -g root -m 0644 "$unit" "$sys/$unit"; done
```

**Optional live Slack only after approval.** Confirm separate private daily and incident destinations and review queued work first. On first setup only, install creates empty protected files. sudoedit writes each webhook privately, one line per file, then lets you enable Slack in TOML. Use an editor without swap or backups. Never put URLs in shell arguments. Skip this block for offline verification.

```bash
for name in daily incident; do
  sudo install -o root -g vps-monitor -m 0640 /dev/null "$etc/$name.webhook"
  sudoedit "$etc/$name.webhook"
done
sudoedit "$config"
```

## 4. Validate, start and observe

Privileged namei inspects every path component. id checks account memberships. Require no extra service privileges or agent membership in the service group. The tests run as agent and must find no writable installation paths or readable private files. verify parses units and dependencies without starting them. doctor runs offline as the service user. daemon-reload refreshes the manager's unit definitions globally without restarting services. Inspect effective files for unintended overrides before activation.

```bash
id vps-monitor
id agent
sudo namei -l "$bin" "$lib/collectors/metrics.sh" "$config" "$etc/system.token" "$data"
for path in "$lib" "$bin" "$lib/collectors" "$lib/collectors/metrics.sh" "$etc" "$sys" "${units[@]/#/$sys/}"; do
  sudo -u agent /usr/bin/test ! -w "$path"
done
sudo -u agent /usr/bin/test ! -r "$etc/system.token"
sudo -u agent /usr/bin/test ! -x "$data"
sudo systemd-analyze verify "${units[@]/#/$sys/}"
sudo -u vps-monitor "$bin" doctor --config "$config"
sudo systemctl daemon-reload
systemctl cat "${units[@]}"
```

start launches the daemon under its dedicated UID. systemd manages /run/vps-monitor and the service creates the ingestion socket. Startup can initialize or migrate storage and dispatch approved work. Privileged stat checks the socket type, owner, group and mode. Expect a socket owned by vps-monitor:vps-monitor with mode 660. The agent test confirms denied access. enable --now writes boot links and arms only these timers. Each job requires the daemon, so it starts on demand after reboot. A missed report can run immediately. Missed measurements stay missing.

```bash
sudo systemctl start vps-monitor.service
sudo stat -c '%F %U:%G %a' /run/vps-monitor/ingest.sock
sudo -u agent /usr/bin/test ! -w /run/vps-monitor/ingest.sock
sudo systemctl enable --now "${timers[@]}"
```

Wait for a scheduled slot. The privileged status commands read private diagnostics as the service user. journalctl reads recent unit logs only. Keep raw output private. Check actual trigger times, successful job exits and fresh storage independently. A oneshot can be inactive after success.

```bash
systemctl is-active vps-monitor.service "${timers[@]}"
systemctl list-timers --all "${timers[@]}"
systemctl show "${jobs[@]}" -p Id -p Result -p ExecMainStatus -p ExecMainStartTimestamp
sudo -u vps-monitor "$bin" status --config "$config"
sudo -u vps-monitor "$bin" slack status --config "$config"
sudo journalctl -u vps-monitor.service -u "${jobs[0]}" -u "${jobs[1]}" -n 40 --no-pager
free -b
LC_ALL=C df -B1 --output=used,avail,target /
```

After warm-up observe a full 08:00 to 08:00 Asia/Yangon window, excluding the endpoint. Require at least **286 distinct valid slots of 288**, no unexplained duplicates and one report received by 08:05. Verify the incident destination separately with an authorized labeled test. Mark live delivery pending if disabled or unconfirmed. Save redacted comparisons, test output, mock retry trace, counts, timer times and receipt evidence per [1E](implementation-plan.md#1e-install-and-observe). Exercise disk transitions only with isolated fixtures.

## 5. Stop and roll back

Run from the same shell with the variables from section 1. disable --now removes boot links and stops future triggers. The first stop ends any running jobs. The second stops the daemon and releases runtime files. Confirm all units are inactive before touching files. On first-install failure leave the installation stopped. Preserve the account, database, config and journal for diagnosis.

```bash
sudo systemctl disable --now "${timers[@]}"
sudo systemctl stop "${jobs[@]}"
sudo systemctl stop vps-monitor.service
systemctl show "${timers[@]}" "${jobs[@]}" vps-monitor.service -p Id -p ActiveState
```

For an upgrade, confirm the recorded root-only save path and matching prior revision. mktemp reserves a separate private failure archive. Each mv preserves a failed tree. Each cp restores its matching previous tree or unit with metadata. Retain the current database if verified compatible.

```bash
test -n "${save:?Use the recorded backup path}"
failed=$(sudo mktemp -d /var/lib/vps-monitor-failed.XXXXXXXX)
sudo mv "$lib" "$failed/lib"
sudo mv "$etc" "$failed/etc"
sudo cp -a "$save/lib" "$lib"
sudo cp -a "$save/etc" "$etc"
for unit in "${units[@]}"; do sudo cp -a "$save/units/$unit" "$sys/$unit"; done
```

**Incompatible schema only.** Stay stopped until the isolated restore passes and you approve the recovery point. The move preserves newer records separately. The copy returns active storage to the matching snapshot, omitting all later changes from active history.

```bash
sudo mv "$data" "$failed/data"
sudo cp -a "$save/data" "$data"
```

The editor changes only the restored configuration. Set Slack to disabled before restarting.

```bash
sudoedit "$config"
```

Reconcile restored credentials and pending or already delivered messages before permitting dispatch. Repeat section 4 including daemon-reload and restore only the previously active schedules. If checks fail, keep everything stopped and retain both copies.
