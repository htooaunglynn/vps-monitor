#!/usr/bin/env bash
# Never execute the administrative entry point or use live paths.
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
grep -qx 'enable --now vps-monitor-collect.timer vps-monitor-report.timer' actions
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
grep -qx 'enable --now vps-monitor-dashboard.service' actions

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
