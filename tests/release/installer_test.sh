#!/usr/bin/env bash
# Run unprivileged. Use fixtures only and reject invalid CLI arguments before preflight.
set -euo pipefail
[[ $EUID != 0 ]] || exit 1
repo=$(cd "$(dirname "$0")/../.." && pwd)
original_path=$PATH
source "$repo/deploy/install.sh"
export PATH=$original_path
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
cd "$scratch"
cp "$repo/deploy/config.example.toml" .
printf '%064d\n' 1 > REVISION
units=$scratch
etc=$scratch
lib=$scratch

# All service operations are simulated.
systemctl() { printf '%s\n' "$*" >> "$scratch/actions"; }
systemd-analyze() { :; }
as_monitor() {
    if [[ $1 == status ]]; then printf '{"system_freshness":"%s"}\n' "$freshness"; fi
}
ss() { :; }
curl() { printf '401'; }

# systemd 263 exits 1 on an unmatched pattern. Empty inventory is normal,
# while a failed manager query must never be treated as an empty inventory.
mock_inventory() {
    [[ $* == "list-unit-files --no-legend --no-pager" ]] || return 1
    printf '%s\n' "$inventory"
    return "$manager_status"
}
manager_status=0
inventory='unrelated.service enabled enabled'
require_no_units mock_inventory
inventory='vps-monitor-collect.timer disabled enabled'
if (require_no_units mock_inventory); then exit 1; fi
inventory=
manager_status=1
if (require_no_units mock_inventory); then exit 1; fi

# Exercise the default prompts, including the final opt-in.
printf '\n\n\nn\nn\nn\nn\nn\ny\n' > answers
configure < answers
render_config > result.toml
grep -qx 'server_id = "arch-dev"' result.toml
grep -qx 'enabled = false' result.toml
freshness=fresh
(activate)
grep -qx -- '--quiet enable --now vps-monitor-collect.timer vps-monitor-report.timer' actions
if grep -Eq 'dashboard|users|heartbeat|reconcile|backup|prune' actions; then exit 1; fi

# Failed activation must stop new units and preserve the configuration.
freshness=stale
set +e
(set -e; activate)
result=$?
set -e
[[ $result != 0 && -f result.toml ]]
grep -qx 'stop vps-monitor.service' actions

printf 'my-host\n\ndash.example.org\nn\nn\nn\nn\nn\ny\n' > answers
configure < answers
render_config > web.toml
grep -qx 'server_id = "my-host"' web.toml
grep -qx 'origin = "https://dash.example.org"' web.toml
grep -qx 'rp_id = "dash.example.org"' web.toml
freshness=fresh
(activate)
grep -qx -- '--quiet enable --now vps-monitor-dashboard.service' actions

ln -s missing broken
for path in broken result.toml; do
    if (absent "$path"); then exit 1; fi
done
if (configure <<< '../invalid'); then exit 1; fi
if (configure <<< $'alias\n\nhttps://host.test/path'); then exit 1; fi
if (configure < /dev/null); then exit 1; fi
printf 'alias\n\n\nn\nn\nn\nn\nn\nn\n' > answers
if (configure < answers); then exit 1; fi
echo 'PASS isolated installer checks'

# No optional prompts, writes, or service operations before confirmation.
services=(vps-monitor.service)
printf 'monitor.example.org\ny\n' > answers
minimal_config < answers
render_config > minimal.toml
grep -qx 'rp_id = "monitor.example.org"' minimal.toml
grep -qx 'enabled = false' minimal.toml
[[ $server == arch-dev && $agent == false && -z $recipient && -z $heartbeat ]]
if (minimal_config <<< $'monitor.example.org\nn'); then exit 1; fi
if (minimal_config <<< $'bad/name\ny'); then exit 1; fi
if (ss() { echo occupied; }; minimal_config <<< $'monitor.example.org\ny'); then exit 1; fi

# Existing dashboard identity is reused without prompting or rewriting.
host=monitor.example.org
freshness=fresh
before=$(cksum minimal.toml)
resume_local < /dev/null
[[ $before == "$(cksum minimal.toml)" ]]
echo 'PASS minimal installer and existing dashboard'

# Preserve enrollment unless the service detects a changed inventory.
(
    systemctl() { return 0; }
    as_monitor() { printf '%s\n' "$*" >> "$scratch/backup-actions"; }
    check_backup_inventory < /dev/null
    [[ $(wc -l < "$scratch/backup-actions") -eq 1 ]]
    grep -q '^db verify ' "$scratch/backup-actions"
)
(
    systemctl() { return 0; }
    as_monitor() {
        case "$2" in
            verify) [[ -f "$scratch/enrolled" ]] ;;
            enroll) touch "$scratch/enrolled" ;;
            *) exit 1 ;;
        esac
    }
    printf 'y\nage1%058d\n' 1 > answers
    check_backup_inventory < answers
    [[ -f $scratch/enrolled ]]
)
echo 'PASS backup inventory checks'

# A non-root invocation with an invalid mode must stop before preflight.
# Exercise the actual Bash entry point, since sourcing skips argument forwarding.
if message=$(bash "$repo/deploy/install.sh" --invalid-mode 2>&1); then exit 1; fi
[[ $message == 'Installation stopped. Expected setup, --preview or --advanced.' ]] || exit 1
echo 'PASS installer argument forwarding'

# The printable link is available even without clickable terminal links.
runner=mock_runner
mock_runner() { printf 'https://dash.cloudflare.com/?fixture\n'; }
token_prompt > prompt.txt <<< $'?\nsynthetic'
[[ $token == synthetic ]]
grep -q 'https://dash.cloudflare.com/?fixture' prompt.txt
if grep -q synthetic prompt.txt; then exit 1; fi
echo 'PASS Cloudflare link fallback'

# No service, account or removal commands in this block may reach the host.
(
    etc=$scratch/config
    state=$scratch/data
    lib=$scratch/lib
    agentetc=$scratch/agent
    heart=$scratch/heartbeat
    units=$scratch/system
    userunits=$scratch/user
    host=monitor.example.org
    mkdir -p "$etc/setup" "$state" "$lib" "$units" "$userunits"
    touch "$units/vps-monitor-dashboard.service" "$units/vps-monitor-collect.timer"
    cat > "$etc/setup/state.json" <<'STATE'
{"Host":"monitor.example.org","Marker":"vps_monitor_0123456789abcdef01234567","Tunnel":"11111111-1111-1111-1111-111111111111","DNS":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","TunnelName":"vps-monitor-monitor.example.org-123456789abc"}
STATE
    log=$scratch/removal-actions
    : > "$log"
    readlink() { echo "$lib/vps-monitor"; }
    getent() {
        if [[ $1 == passwd ]]; then echo 'vps-monitor:x:990:991::/nonexistent:/usr/bin/nologin'
        else echo 'vps-monitor:x:991:'; fi
    }
    trusted_path() { :; }
    findmnt() { echo "${mounts_fixture:-/}"; }
    stat() { echo '0:700'; }
    systemctl() { if [[ $1 != list-units ]]; then echo "systemctl $*" >> "$log"; fi; }
    userdel() { echo "userdel $*" >> "$log"; }
    groupdel() { echo "groupdel $*" >> "$log"; }
    rm() { echo "remove $*" >> "$log"; }
    # Keep the outer fixture cleanup trap outside of these mocked commands.
    trap - EXIT
    uninstall_monitor --preview > checklist
    grep -q '11111111-1111-1111-1111-111111111111.cfargotunnel.com' checklist
    grep -q 'vps_monitor_0123456789abcdef01234567_cache' checklist
    grep -q 'vps-monitor-monitor.example.org-123456789abc' checklist
    grep -q 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' checklist
    if (uninstall_monitor <<< DELETE) >/dev/null 2>&1; then exit 1; fi
    if (mounts_fixture="$state/nested"; uninstall_monitor --preview) >/dev/null 2>&1; then exit 1; fi
    ln -s "$lib" "$state-rollback.12345678"
    if (uninstall_monitor --preview) >/dev/null 2>&1; then exit 1; fi
    unlink "$state-rollback.12345678"
    [[ ! -s $log ]]
    backup=$state-rollback.abcdefgh
    mkdir -p "$backup/lib" "$backup/etc"
    touch "$backup/lib/REVISION" "$backup/lib/vps-monitor" "$backup/etc/config.toml"
    uninstall_confirm() { return 0; }
    yes_to() { return 0; }
    token_prompt() { token=synthetic; }
    mock_runner() { [[ $* == 'setup cleanup' ]] && cat >/dev/null; return 1; }
    uninstall_monitor > result
    grep -q 'Cloudflare cleanup skipped or incomplete' result
    grep -q 'removed locally' result
    grep -Fq "$backup" "$log"
    grep -q 'userdel vps-monitor' "$log"
    grep -q 'systemctl stop vps-monitor.service' "$log"
    if grep -Eq 'synthetic|/mnt/offsite|userdel agent' "$log" result; then exit 1; fi
)
echo 'PASS simulated uninstall, refusal, preview and manual Cloudflare fallback'
