#!/usr/bin/bash
# First install from a checksum-verified release in private administrator staging.
set -euo pipefail
export PATH=/usr/bin:/bin LC_ALL=C SYSTEMD_PAGER=cat
umask 077

name=vps-monitor
lib=/usr/local/lib/vps-monitor
etc=/etc/vps-monitor
state=/var/lib/vps-monitor
units=/etc/systemd/system
userunits=/etc/systemd/user
agentetc=/etc/vps-monitor-agent
heart=/var/lib/vps-monitor-heartbeat
dest=/mnt/offsite/vps-monitor
system_units=(vps-monitor.service vps-monitor-{collect,report,backup,prune,reconcile,heartbeat@}.{service,timer} vps-monitor-{dashboard,users}.service)
timers=(vps-monitor-collect.timer vps-monitor-report.timer)
services=(vps-monitor.service)

die() { printf 'Installation stopped. %s\n' "$1" >&2; exit 1; }
absent() { [[ ! -e $1 && ! -L $1 ]] || die "Existing path $1. Follow the upgrade runbook."; }
yes_to() {
    local answer
    read -r -p "$1 [y/N] " answer || die 'Input closed.'
    [[ $answer == y || $answer == Y ]]
}
secret() {
    read -rs -p "$2 " "$1" || die 'Input closed.'
    printf '\n'
}
as_monitor() {
    runuser -u "$name" -- "$lib/vps-monitor" "$@"
}
agent_manager() {
    systemctl --user --machine=agent@.host "$@"
}

# Some systemd versions report an unmatched unit pattern as a failure.
# Filter locally so an empty result differs from an unavailable manager.
require_no_units() {
    local found
    found=$("$1" list-unit-files --no-legend --no-pager | awk '$1 ~ /^vps-monitor/ {print $1}') ||
        die "Cannot list unit files using $1."
    [[ -z $found ]] || die "Existing vps-monitor units detected by $1."
}

preflight() {
    [[ $EUID == 0 && -t 0 && $(uname -sm) == 'Linux x86_64' && -f /etc/arch-release && -d /run/systemd/system ]] ||
        die 'Use the verified release command on an x86-64 Arch Linux host running systemd, from an administrator terminal.'
    [[ $(pwd -P) == /var/tmp/vps-monitor.???????? && $(stat -c '%u:%a' .) == 0:700 ]] ||
        die 'Expected a private root-owned release staging directory.'
    for path in "${system_units[@]}" vps-monitor-agent.{service,timer} vps-monitor metrics.sh agent-metrics.sh send.sh memory.jq config.example.toml REVISION; do
        [[ -f $path && ! -L $path && $(stat -c %u "$path") == 0 ]] || die 'Incomplete release.'
    done
    for tool in bash awk df sleep openssl systemctl systemd-analyze runuser useradd nologin flock install curl getent find free; do
        command -v "$tool" >/dev/null || die "Missing dependency $tool."
    done
    for path in /usr /usr/local /usr/local/lib /usr/local/bin /etc /etc/systemd "$units" "$userunits" /var /var/lib /run; do
        [[ ! -L $path ]] || die "Unexpected link at $path."
        if [[ -e $path ]]; then
            [[ -d $path && $(stat -c %u "$path") == 0 && $(find "$path" -maxdepth 0 -perm /022 -print) == "" ]] || die "Unsafe parent $path."
        fi
    done
    exec 9>/run/vps-monitor-install.lock
    flock -n 9 || die 'Another install is running.'
    for path in "$lib" "$etc" "$state" "$agentetc" "$heart" /usr/local/bin/vps-monitor /run/vps-monitor{,-dashboard,-users}; do
        absent "$path"
    done
    for path in /usr/lib/systemd/user/vps-monitor* /run/systemd/user/vps-monitor* "$units"/vps-monitor* "$userunits"/vps-monitor* /run/systemd/system/vps-monitor* /usr/lib/systemd/system/vps-monitor*; do
        absent "$path"
    done
    getent passwd "$name" >/dev/null && die 'Service identity already exists.'
    getent group "$name" >/dev/null && die 'Service group already exists.'
    [[ $(timedatectl show -p NTPSynchronized --value) == yes ]] || die 'Synchronize the host clock first.'
    require_no_units systemctl
    df -h /
    free -h
}

configure() {
    read -r -p 'Server alias [arch-dev] ' server
    server=${server:-arch-dev}
    [[ $server =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}$ ]] || die 'Invalid server alias.'
    read -r -p 'Network interface for rates [skip] ' iface
    if [[ -n $iface ]]; then
        [[ $iface =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$ && -d /sys/class/net/$iface ]] || die 'Invalid interface.'
    fi
    read -r -p 'Approved dashboard DNS name without https:// [skip] ' host
    if [[ -n $host ]]; then
        [[ $host != monitor.test && ${#host} -le 253 && $host =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || die 'Invalid hostname.'
        command -v ss >/dev/null || die 'Install iproute2 first.'
        local busy
        busy=$(ss -H -ltn 'sport = :8080')
        [[ -z $busy ]] || die 'Port 8080 is occupied.'
        services+=(vps-monitor-dashboard.service)
    fi
    slack=false
    if yes_to 'Enable real Slack incident and daily messages?'; then
        secret daily 'Daily webhook URL'
        secret incident 'Incident webhook URL'
        local pattern='^https://hooks[.]slack[.]com/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$'
        [[ $daily =~ $pattern && $incident =~ $pattern && $daily != "$incident" ]] || die 'Expected two distinct Slack webhook URLs.'
        slack=true
    fi
    if yes_to 'Reconcile existing protected summaries every five minutes?'; then
        [[ -d /var/lib/vps-monitor-reports ]] || die 'Prepare the protected report directory first.'
        timers+=(vps-monitor-reconcile.timer)
    fi
    agent=false
    if yes_to 'Enable agent memory and rootless docker.service readings, add agent to a new socket group and start its user timer?'; then
        [[ $(id -u agent) != 0 && -S /run/user/$(id -u agent)/bus ]] || die 'An active agent user manager is required.'
        getent group vps-monitor-users >/dev/null && die 'Socket group already exists.'
        require_no_units agent_manager
        services+=(vps-monitor-users.service)
        agent=true
    fi
    recipient=
    if yes_to 'Enable encrypted daily backups on an existing /mnt/offsite mount and verified pruning?'; then
        [[ ! -L /mnt/offsite && $(stat -c %u /mnt/offsite) == 0 && -z $(find /mnt/offsite -maxdepth 0 -perm /022 -print) ]] || die 'Use a root-controlled mount.'
        mountpoint -q /mnt/offsite || die 'Independent storage must already be mounted.'
        absent "$dest"
        read -r -p 'Public age recipient (age1...) ' recipient
        [[ $recipient =~ ^age1[a-z0-9]{58}$ ]] || die 'Expected an age public recipient.'
        timers+=(vps-monitor-backup.timer vps-monitor-prune.timer)
    fi
    heartbeat=
    if yes_to 'Send real check-ins to an independent HTTPS receiver?'; then
        secret heartbeat 'Private receiver URL'
        [[ $heartbeat =~ ^https://[a-zA-Z0-9.-]+(:[0-9]+)?(/[^[:space:]#]*)?$ ]] || die 'Invalid receiver URL.'
        timers+=(vps-monitor-heartbeat@primary.timer)
    fi
    printf 'Install %s for %s. Slack enabled = %s.\n' "$(<REVISION)" "$server" "$slack"
    printf 'Start %s\n' "${services[@]}" "${timers[@]}"
    if [[ $agent == true ]]; then printf 'Start vps-monitor-agent.timer as agent.\n'; fi
    yes_to 'Create the service account, install files and activate the selected modules?' || die 'Cancelled.'
}

render_config() {
    sed -e "s/^server_id = .*/server_id = \"$server\"/" \
        -e "s/^enabled = false/enabled = $slack/" config.example.toml
    if [[ -n $host ]]; then
        printf '\n[web]\norigin = "https://%s"\nrp_id = "%s"\n' "$host" "$host"
    fi
    if [[ $agent == true ]]; then
        printf '\n[users]\nservices = ["engine"]\ncontainers = []\n'
    fi
}

write_files() {
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/bin/nologin "$name"
    for dir in /usr/local/bin "$userunits"; do
        [[ -d $dir ]] || install -d -m 0755 "$dir"
    done
    install -d -m 0755 "$lib" "$lib/collectors" "$lib/user"
    install -m 0755 vps-monitor "$lib/"
    install -m 0644 REVISION "$lib/"
    ln -s "$lib/vps-monitor" /usr/local/bin/vps-monitor
    install -m 0755 metrics.sh "$lib/collectors/"
    install -m 0755 agent-metrics.sh "$lib/user/metrics.sh"
    install -m 0755 send.sh "$lib/user/"
    install -m 0644 memory.jq "$lib/user/"
    install -d -g "$name" -m 0750 "$etc"
    install -d -o "$name" -g "$name" -m 0700 "$state"
    render_config > config.toml
    if [[ -n $iface ]]; then
        sed -i "s/^# network_interface = .*/network_interface = \"$iface\"/" config.toml
    fi
    openssl rand -hex 32 > system.token
    install -g "$name" -m 0640 config.toml system.token "$etc/"
    if [[ $slack == true ]]; then
        printf '%s\n' "$daily" > daily.webhook
        printf '%s\n' "$incident" > incident.webhook
        install -g "$name" -m 0640 daily.webhook incident.webhook "$etc/"
    fi
    if [[ $agent == true ]]; then
        groupadd --system vps-monitor-users
        usermod -aG vps-monitor-users agent
        install -d -m 0750 -g vps-monitor-users "$agentetc"
        openssl rand -base64 32 | tr -- '+/' '-_' | tr -d '=\n' > agent.token
        install -o agent -m 0400 agent.token "$agentetc/"
        install -g "$name" -m 0640 agent.token "$etc/users.token"
        printf '{"server_id":"%s","services":{"engine":"docker.service"},"containers":{}}\n' "$server" > agent.json
        install -g vps-monitor-users -m 0640 agent.json "$agentetc/"
    fi
    if [[ -n $heartbeat ]]; then
        install -d -m 0750 -g "$name" "$heart"
        install -d -m 0700 -o "$name" -g "$name" "$heart/primary"
        printf '%s\n' "$heartbeat" > receiver.url
        install -m 0400 -o "$name" -g "$name" receiver.url "$heart/primary/"
    fi
    install -m 0644 "${system_units[@]}" "$units/"
    sed -i "s/ arch-dev / $server /" "$units/vps-monitor-heartbeat@.service"
    install -m 0644 vps-monitor-agent.{service,timer} "$userunits/"
}

stop_partial_install() {
    trap - EXIT
    set +e
    printf 'Activation failed. Stopping new units and preserving files for diagnosis.\n' >&2
    if [[ $agent == true ]]; then agent_manager disable --now vps-monitor-agent.timer; fi
    systemctl disable --now "${timers[@]}" "${services[@]:1}"
    systemctl stop vps-monitor-{collect,report,reconcile,backup,prune}.service vps-monitor-heartbeat@primary.service
    systemctl stop vps-monitor.service
    exit 1
}

activate() {
    systemd-analyze verify --man=no "${system_units[@]/#/$units/}"
    as_monitor doctor --config "$etc/config.toml"
    systemctl daemon-reload
    trap stop_partial_install EXIT
    systemctl start vps-monitor.service
    systemctl start vps-monitor-collect.service
    as_monitor status --config "$etc/config.toml" | jq -e '.system_freshness=="fresh"' >/dev/null
    if [[ -n $host ]]; then
        systemctl enable --now vps-monitor-dashboard.service
        local code
        code=$(curl -q --silent --noproxy '*' --max-time 3 --retry 4 --retry-connrefused \
            -H "Host: $host" -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/overview)
        [[ $code == 401 ]]
    fi
    if [[ $agent == true ]]; then
        systemctl enable --now vps-monitor-users.service
        agent_manager daemon-reload
        agent_manager enable --now vps-monitor-agent.timer
    fi
    if [[ " ${timers[*]} " == *' vps-monitor-reconcile.timer '* ]]; then
        systemctl start vps-monitor-reconcile.service
    fi
    if [[ -n $recipient ]]; then
        mountpoint -q /mnt/offsite
        install -d -m 0700 -o "$name" -g "$name" "$dest"
        as_monitor db enroll "$state" "$recipient"
        systemctl start vps-monitor-backup.service
    fi
    systemctl enable --now "${timers[@]}"
    for unit in "${services[@]}" "${timers[@]}"; do
        systemctl is-active --quiet "$unit"
    done
    trap - EXIT
    printf 'Installed. First host sample verified. Config: %s/config.toml\n' "$etc"
    printf 'Status: sudo -u vps-monitor %s/vps-monitor status --config %s/config.toml\n' "$lib" "$etc"
    if [[ $agent == true ]]; then printf 'Verify the next agent slot after group membership refresh.\n'; fi
    if [[ -n $host ]]; then printf 'Dashboard on 127.0.0.1:8080. Configure HTTPS and local passkey approval separately.\n'; fi
}

main() {
    trap 'printf "Installer failed at line %s (exit %s).\n" "$LINENO" "$?" >&2' ERR
    set -E
    preflight
    configure
    if ! command -v jq >/dev/null; then
        yes_to 'Install missing jq from the configured Arch repositories?' || die 'jq is required.'
        pacman -S --needed jq
    fi
    write_files
    activate
}
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main; fi
