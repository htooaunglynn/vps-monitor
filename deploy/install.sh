#!/usr/bin/bash
# Bootstrap from verified administrator staging or resume from the installed copy.
set +x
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

die() { printf '%s stopped. %s\n' "${operation:-Installation}" "$1" >&2; exit 1; }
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
    for path in install.sh "${system_units[@]}" vps-monitor-agent.{service,timer} vps-monitor metrics.sh agent-metrics.sh send.sh memory.jq config.example.toml REVISION; do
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
    if [[ -e $lib/REVISION ]]; then
        runner="$PWD/vps-monitor"
        inventory
        summary
        if [[ $mode == --preview ]]; then exit 0; fi
        [[ $mode == setup && -t 1 ]] || die 'Use setup for an existing installation.'
        cmp -s vps-monitor-dashboard.service "$units/vps-monitor-dashboard.service" || die 'Incompatible dashboard unit. Review the upgrade runbook.'
        yes_to 'Resume this installation without replacing the installed binary?' || die 'Cancelled.'
        resume_local
        publish_dashboard
        exit 0
    fi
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
    printf "\nHost checks passed.\n"
}

write_agent() {
    groupadd --system vps-monitor-users
    usermod -aG vps-monitor-users agent
    install -d -m 0750 -g vps-monitor-users "$agentetc"
    openssl rand -base64 32 | tr -- '+/' '-_' | tr -d '=\n' > agent.token
    install -o agent -m 0400 agent.token "$agentetc/"
    install -g "$name" -m 0640 agent.token "$etc/users.token"
    printf '{"server_id":"%s","services":{"engine":"docker.service"},"containers":{}}\n' "$server" > agent.json
    install -g vps-monitor-users -m 0640 agent.json "$agentetc/"
}

write_slack() {
    printf '%s\n' "$daily" > daily.webhook
    printf '%s\n' "$incident" > incident.webhook
    install -g "$name" -m 0640 daily.webhook incident.webhook "$etc/"
}

ask_slack() {
    secret daily 'Daily webhook URL'
    secret incident 'Incident webhook URL'
    local pattern='^https://hooks[.]slack[.]com/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$'
    [[ $daily =~ $pattern && $incident =~ $pattern && $daily != "$incident" ]] || die 'Expected two distinct Slack webhook URLs.'
    slack=true
}

ask_agent() {
    [[ $(id -u agent) != 0 && -S /run/user/$(id -u agent)/bus ]] || die 'An active agent user manager is required.'
    getent group vps-monitor-users >/dev/null && die 'Socket group already exists.'
    require_no_units agent_manager
    services+=(vps-monitor-users.service)
    agent=true
}

ask_backup() {
    [[ ! -L /mnt/offsite && $(stat -c %u /mnt/offsite) == 0 && -z $(find /mnt/offsite -maxdepth 0 -perm /022 -print) ]] || die 'Use a root-controlled mount.'
    mountpoint -q /mnt/offsite || die 'Independent storage must already be mounted.'
    absent "$dest"
    read -r -p 'Public age recipient (age1...) ' recipient
    [[ $recipient =~ ^age1[a-z0-9]{58}$ ]] || die 'Expected an age public recipient.'
    timers+=(vps-monitor-backup.timer vps-monitor-prune.timer)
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
        ask_slack
    fi
    if yes_to 'Reconcile existing protected summaries every five minutes?'; then
        [[ -d /var/lib/vps-monitor-reports ]] || die 'Prepare the protected report directory first.'
        timers+=(vps-monitor-reconcile.timer)
    fi
    agent=false
    if yes_to 'Enable agent memory and rootless docker.service readings, add agent to a new socket group and start its user timer?'; then
        ask_agent
    fi
    recipient=
    if yes_to 'Enable encrypted daily backups on an existing /mnt/offsite mount and verified pruning?'; then
        ask_backup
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
    install -m 0755 vps-monitor install.sh "$lib/"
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
        write_slack
    fi
    if [[ $agent == true ]]; then
        write_agent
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
        systemctl --quiet enable --now vps-monitor-dashboard.service
        local code
        code=$(curl -q --silent --noproxy '*' --max-time 3 --retry 4 --retry-connrefused \
            -H "Host: $host" -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/overview)
        [[ $code == 401 ]]
    fi
    if [[ $agent == true ]]; then
        systemctl --quiet enable --now vps-monitor-users.service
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
    systemctl --quiet enable --now "${timers[@]}"
    for unit in "${services[@]}" "${timers[@]}"; do
        systemctl is-active --quiet "$unit"
    done
    trap - EXIT
    if [[ ${mode:-} == setup ]]; then printf '\n[2/3] '; fi
    printf 'Monitoring active. First sample verified.\n'
    printf 'Check status with  sudo vps-monitor status\n'
    if [[ $agent == true ]]; then printf 'Verify the next agent slot after group membership refresh.\n'; fi
    if [[ -n $host && ${mode:-} != setup ]]; then printf 'Dashboard on 127.0.0.1:8080. Configure HTTPS and local passkey approval separately.\n'; fi
}

# Default setup only asks for the dashboard identity. The explicit advanced
# install keeps the original headless and optional integration workflow.
minimal_config() {
    server=arch-dev iface= slack=false agent=false recipient= heartbeat=
    printf "\n[1/3] Choose the dashboard hostname\n"
    ask_host
    services+=(vps-monitor-dashboard.service)
    printf 'Install local monitoring and publish https://%s through a dedicated Cloudflare tunnel.\n' "$host"
    yes_to 'Continue with this permanent passkey hostname?' || die 'Cancelled.'
}

ask_host() {
    read -r -p 'Dashboard hostname (e.g. monitor.example.org): ' host || die 'Input closed.'
    [[ $host != monitor.test && ${#host} -le 253 && $host =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || die 'Enter a hostname without https:// or a path.'
    local busy
    busy=$(ss -H -ltn 'sport = :8080') || die 'Cannot inspect port 8080. Check iproute2.'
    [[ -z $busy ]] || die 'Port 8080 already in use.'
}

trusted_path() {
    local mode
    mode=$(stat -c %a "$1") || die "Missing required path: $1"
    [[ ! -L $1 && $(stat -c %u "$1") == 0 ]] && (( (8#$mode & 022) == 0 )) ||
        die "Expected an administrator-owned path: $1"
}

inventory() {
    local p
    for p in /usr/local /usr/local/lib "$units" "$lib" "$lib/vps-monitor" "$lib/REVISION" "$etc" "$etc/config.toml" "$etc/system.token" "$units/vps-monitor.service" "$units/vps-monitor-dashboard.service"; do
        trusted_path "$p"
    done
    [[ $(<"$lib/REVISION") =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ && -d $state && ! -L $state && $(stat -c '%U:%a' "$state") == "$name:700" ]] ||
        die 'Unknown or partial install. Check the release and data directory before continuing.'
    info=$("$runner" setup inspect --config "$etc/config.toml") || die 'Incompatible configuration.'
    server=$(jq -er '.server' <<< "$info")
    host=$(jq -r '.host' <<< "$info")
    [[ $(jq -r '.database' <<< "$info") == "$state/monitor.sqlite" ]] || die 'Nonstandard storage. Review the upgrade runbook.'
    if [[ -e $etc/setup || -L $etc/setup ]]; then
        trusted_path "$etc/setup"
        [[ -d $etc/setup && $(stat -c %a "$etc/setup") == 700 ]] || die 'Unsafe setup directory.'
    fi
    absent "$state/auth-test.db"
    as_monitor doctor --config "$etc/config.toml"
}

summary() {
    local unit
    printf 'Dashboard: %s\n' "${host:-not configured}"
    for unit in vps-monitor.service vps-monitor-collect.timer vps-monitor-report.timer vps-monitor-dashboard.service vps-monitor-tunnel.service; do
        if systemctl is-active --quiet "$unit"; then printf '%s active\n' "$unit"
        else printf '%s inactive or missing\n' "$unit"; fi
    done
    if [[ ! -x /usr/bin/cloudflared ]]; then echo 'Missing cloudflared. Setup can install it from Arch.'; fi
    if [[ -f $etc/setup/state.json ]] && jq -e --arg h "$host" '.Host==$h and .Verified==true' "$etc/setup/state.json" >/dev/null; then
        echo 'Last publication verified. Current public access requires a separate check.'
    else
        echo 'Public access unverified. Run vps-monitor setup to continue.'
    fi
}

# Keep a private rollback copy. Validate as the service identity before rename.
commit_config() {
    local candidate=$1
    as_monitor doctor --config "$candidate"
    local backup
    backup=$(mktemp "$etc/config.previous.XXXXXXXX")
    cp -- "$etc/config.toml" "$backup"
    printf 'Configuration rollback copy: %s\n' "$backup"
    mv -T "$candidate" "$etc/config.toml"
}

candidate_config() {
    candidate=$(mktemp "$etc/config.new.XXXXXXXX")
    install -g "$name" -m 0640 "$etc/config.toml" "$candidate"
}

resume_local() {
    if [[ -z $host ]]; then
        absent "$state/auth.sqlite"
        ask_host
        yes_to "Add the dashboard at https://$host and pin this passkey hostname?" || die 'Cancelled.'
        candidate_config
        printf '\n[web]\norigin = "https://%s"\nrp_id = "%s"\n' "$host" "$host" >> "$candidate"
        commit_config "$candidate"
    fi
    systemd-analyze verify --man=no "$units/vps-monitor-dashboard.service"
    systemctl daemon-reload
    systemctl --quiet enable --now vps-monitor.service vps-monitor-collect.timer vps-monitor-report.timer vps-monitor-dashboard.service
    as_monitor status --config "$etc/config.toml" | jq -e '.system_freshness=="fresh"' >/dev/null ||
        die 'Waiting for a fresh collection. Check the collector timer and rerun setup.'
}

# Adding auth.sqlite or maintenance.sqlite changes the encrypted backup inventory.
check_backup_inventory() {
    local key
    if systemctl is-enabled --quiet vps-monitor-backup.timer || systemctl is-active --quiet vps-monitor-backup.timer; then
        if ! as_monitor db verify "$state"; then
            echo 'Check the existing backup inventory before continuing. A new store needs enrollment.'
            yes_to 'Enroll the new stores using the existing public recipient?' || die 'Check backup enrollment before continuing.'
            read -r -p 'Existing public age recipient: ' key
            [[ $key =~ ^age1[a-z0-9]{58}$ ]] || die 'Invalid public recipient.'
            as_monitor db enroll "$state" "$key"
            as_monitor db verify "$state"
            echo 'Confirm the next verified backup before pruning.'
        fi
    fi
}

token_help() {
    printf '\n1. Open this full URL in your browser (copy the entire line):\n%s\n' "$1"
    cat <<'HELP'

2. If the link fails, open https://dash.cloudflare.com/
   Select your account. Search for "Account API tokens", or go to
   Manage account > Settings > Access management > Account API tokens.
   Choose Create Token > Custom token > Get started.

3. Name it VPS Monitor setup. Check all five permissions:
   Account   Cloudflare Tunnel                  Edit
   Zone      Zone                               Read
   Zone      DNS                                Edit
   Zone      Cache Rules (Cache Settings)       Edit
   Zone      Single Redirect (Dynamic Redirect) Edit
   Limit Zone Resources to the domain containing your dashboard.
   Set a short expiry. Continue to summary > Create Token.

4. Copy the generated token once. Paste only the token below.
   Never paste the URL, token ID, Global API Key or tunnel token.
HELP
}

token_prompt() {
    local link
    link=$("$runner" setup template)
    printf '\nCloudflare API token for %s\n' "$host"
    if [[ -t 1 && ${TERM:-dumb} != dumb ]]; then
        printf '\033]8;;%s\033\\Open the prefilled Cloudflare form\033]8;;\033\\\n' "$link"
    else
        token_help "$link"
    fi
    printf 'If the form is missing, type ? and press Enter for the full link and manual steps.\n'
    printf 'Select your account and limit zone access to the parent domain.\n'
    printf 'Check Zone Read and Tunnel, DNS, Cache Rules and Single Redirect Edit.\n'
    printf 'Create the token, then copy the secret value from Cloudflare.\n'
    while true; do
        secret token 'Paste token (hidden) or type ? for the full URL and instructions: '
        case "$token" in
            '?') token_help "$link" ;;
            *:*|*/*|*[[:space:]]*) echo 'Open URLs in your browser. Paste only the generated API token here.' ;;
            '') echo 'No token entered.'; break ;;
            *) break ;;
        esac
    done
}

cloudflare_guide() {
    local file="$etc/setup/state.json" tunnel='' label='' marker='' dns=''
    [[ -n $host ]] || return 0
    if [[ -f $file && ! -L $file ]] && jq -e --arg h "$host" '
        .Host==$h and (.Marker|test("^vps_monitor_[0-9a-f]{24}\\z")) and
        ((.TunnelName // "")|test("^[a-z0-9._-]{0,128}\\z")) and
        ((.DNS // "")|test("^([0-9a-f]{32})?\\z")) and
        (.Tunnel|test("^([0-9a-f-]{36})?\\z"))' "$file" >/dev/null 2>&1; then
        tunnel=$(jq -r .Tunnel "$file")
        dns=$(jq -r '.DNS // ""' "$file")
        label=$(jq -r '.TunnelName // .Marker' "$file")
        marker=$(jq -r .Marker "$file")
    fi
    printf '\nCloudflare checklist for %s\n' "$host"
    printf 'Open https://dash.cloudflare.com/ and select the account and zone.\n'
    printf 'Skip missing items. Leave shared or unrelated resources alone.\n'
    printf '1. DNS > Records: find the proxied CNAME for %s.\n' "$host"
    if [[ -n $dns ]]; then printf '   Record ID: %s\n' "$dns"; fi
    if [[ -n $tunnel ]]; then printf '   Confirm its target is %s.cfargotunnel.com before deleting.\n' "$tunnel"; fi
    printf '2. Caching > Cache Rules: remove only the cache bypass for %s.\n' "$host"
    printf '3. Rules > Redirect Rules: remove only the HTTP to HTTPS rule for %s.\n' "$host"
    if [[ -n $marker ]]; then printf '   Rule references: %s_cache and %s_https\n' "$marker" "$marker"; fi
    printf '4. Networking > Tunnels: check the published hostname and other routes.\n'
    printf '   Remove only the dedicated tunnel for %s.\n' "$host"
    if [[ -n $label ]]; then printf '   Tunnel name: %s    ID: %s\n' "$label" "${tunnel:-unknown}"; fi
    printf '5. Revoke the temporary setup token in Account API tokens.\n'
}

# Only recognize the private snapshots produced by the upgrade and rollback procedures.
snapshot_dirs() {
    local dir
    for dir in "${state}"-{rollback,failed}.????????; do
        [[ -e $dir || -L $dir ]] || continue
        [[ -d $dir && ! -L $dir && $(stat -c '%u:%a' "$dir") == 0:700 &&
           -f $dir/lib/REVISION && -f $dir/lib/vps-monitor && -f $dir/etc/config.toml ]] ||
            die "Unrecognized backup at $dir. Inspect it before uninstalling."
        remove_dirs+=("$dir")
    done
}

uninstall_plan() {
    local d mounts identity
    [[ $(readlink /usr/local/bin/vps-monitor) == "$lib/vps-monitor" ]] || die 'Unexpected command link.'
    identity=$(getent passwd vps-monitor)
    [[ $identity =~ ^vps-monitor:x:[1-9][0-9]*:[1-9][0-9]*:[^:]*:/nonexistent:/usr/bin/nologin$ &&
       $(getent group vps-monitor) =~ ^vps-monitor:x:[1-9][0-9]*:$ ]] || die 'Unexpected service identity.'
    for d in /usr/local/bin /var/lib /etc/systemd "$userunits" "$lib/install.sh"; do trusted_path "$d"; done
    remove_dirs=("$state" "$etc" "$lib")
    for d in "$agentetc" "$heart"; do
        [[ -e $d || -L $d ]] || continue
        trusted_path "$d"
        remove_dirs+=("$d")
    done
    if [[ -d $agentetc ]]; then
        [[ $(getent group vps-monitor-users) == vps-monitor-users:x:*:agent ]] || die 'Unexpected agent group membership.'
        agent_manager list-unit-files --no-pager >/dev/null || die 'Start the agent user manager and retry.'
    fi
    snapshot_dirs
    mounts=$(findmnt -rn -o TARGET)
    for d in "${remove_dirs[@]}"; do
        [[ -d $d && ! -L $d ]] || die "Unexpected directory $d."
        if awk -v p="$d" '$0==p || index($0,p"/")==1 {found=1} END{exit !found}' <<< "$mounts"; then
            die "Unmount storage under $d before uninstalling."
        fi
    done
    printf '\nRemove VPS Monitor from this server\n'
    printf 'This permanently deletes history, passkeys, sessions, settings and local credentials.\n'
    printf 'It removes the monitor services, timers, account, CLI and these directories:\n'
    printf '  %s\n' "${remove_dirs[@]}"
    printf 'Shared packages, external backups and independently managed reports stay in place.\n'
    if [[ -d $dest ]]; then printf 'Review external archives separately at %s\n' "$dest"; fi
    if [[ -d /var/lib/vps-monitor-reports ]]; then echo 'Review the external report producer and /var/lib/vps-monitor-reports separately.'; fi
    cloudflare_guide
}

uninstall_confirm() {
    local reply
    [[ -t 0 && -t 1 ]] || die 'Use a private interactive terminal.'
    read -r -p 'Type DELETE to permanently remove this local installation: ' reply || return 1
    [[ $reply == DELETE ]]
}

uninstall_monitor() {
    local -a remove_dirs=() installed_units=("${system_units[@]}") enabled=()
    local operation=Uninstall unit token='' active agent_installed=false cleanup=false
    [[ $# == 0 || ( $# == 1 && $1 == --preview ) ]] || die 'Use uninstall or uninstall --preview.'
    uninstall_plan
    if [[ ${1:-} == --preview ]]; then echo 'Preview only. No changes made.'; return; fi
    uninstall_confirm || die 'Cancelled. No changes made.'
    if [[ -n $host && -f $etc/setup/state.json && ! -L $etc/setup/state.json ]] &&
        yes_to 'Also delete the dedicated Cloudflare DNS, rules and tunnel using a temporary token?'; then
        token_prompt
    fi
    active=$(systemctl list-units --state=active,activating,deactivating --no-legend --plain 'vps-monitor-*.service' |
        awk '$1 !~ /^vps-monitor-(dashboard|tunnel|users)\.service$/ {print $1}')
    [[ -z $active ]] || die 'A monitor job is busy. Retry after it finishes.'
    if [[ -d $agentetc ]]; then
        agent_installed=true
        agent_manager disable --now vps-monitor-agent.timer
        agent_manager stop vps-monitor-agent.service
    fi
    if [[ -f $units/vps-monitor-tunnel.service ]]; then installed_units+=(vps-monitor-tunnel.service); fi
    for unit in "${installed_units[@]}"; do
        [[ $unit != *@.* && -f $units/$unit ]] || continue
        case "$unit" in
            *.timer|vps-monitor-dashboard.service|vps-monitor-users.service|vps-monitor-tunnel.service)
                enabled+=("$unit") ;;
        esac
    done
    if [[ -d $heart ]]; then enabled+=(vps-monitor-heartbeat@primary.timer); fi
    if (( ${#enabled[@]} )); then systemctl --quiet disable --now "${enabled[@]}"; fi
    systemctl stop vps-monitor.service
    active=$(systemctl list-units --state=active,activating,deactivating --no-legend --plain 'vps-monitor*')
    [[ -z $active ]] || die 'A monitor job is still running. Wait for it to finish and retry.'
    if [[ -n $token ]]; then
        if printf 'DELETE %s\n%s' "$host" "$token" | "$runner" setup cleanup; then cleanup=true; fi
        unset token
        printf 'Revoke the temporary API token in Cloudflare now.\n'
    fi
    if [[ -n $host && $cleanup == false ]]; then
        printf '\nCloudflare cleanup skipped or incomplete. Save this checklist.\n'
        cloudflare_guide
    fi
    for unit in "${installed_units[@]}"; do
        rm -f -- "$units/$unit"
        if [[ $unit == *.timer ]]; then rm -f -- "/var/lib/systemd/timers/stamp-$unit"; fi
    done
    rm -f -- "$userunits"/vps-monitor-agent.{service,timer} /var/lib/systemd/timers/stamp-vps-monitor-heartbeat@primary.timer
    systemctl daemon-reload
    if [[ $agent_installed == true ]]; then
        agent_manager daemon-reload
        runuser -u agent -- rm -f -- "/run/user/$(id -u agent)"/vps-monitor-agent.{json,lock}
        groupdel vps-monitor-users
    fi
    rm -r --one-file-system -- "${remove_dirs[@]}"
    rm -f -- /usr/local/bin/vps-monitor
    userdel vps-monitor
    if getent group vps-monitor >/dev/null; then groupdel vps-monitor; fi
    rm -f -- /run/vps-monitor-install.lock
    printf '\nVPS Monitor removed locally.\n'
    if [[ -n $host ]]; then printf 'Remove the passkey for %s from your password manager.\n' "$host"; fi
}

publish_dashboard() {
    local code token listener route dir
    code=$(curl -q --silent --noproxy '*' --max-time 3 --retry 4 --retry-connrefused -H "Host: $host" -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/overview)
    [[ $code == 401 ]] || die 'Expected a private dashboard on loopback.'
    listener=$(ss -H -ltn 'sport = :8080' | awk '{print $4}')
    [[ $listener == 127.0.0.1:8080 ]] || die 'Expected only the dashboard loopback listener on port 8080.'
    code=$(curl -q --silent --noproxy '*' --max-time 3 -H 'Host: invalid.invalid' -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/overview)
    [[ $code == 403 ]] || die 'Dashboard accepted a mismatched hostname.'
    for route in ingest/system control/auth/approve auth/invite; do
        code=$(curl -q --silent --noproxy '*' --max-time 3 -X POST -H "Host: $host" -o /dev/null -w '%{http_code}' "http://127.0.0.1:8080/api/v1/$route")
        [[ $code == 404 ]] || die 'Unexpected local administration or ingestion route.'
    done
    check_backup_inventory
    if [[ ! -x /usr/bin/cloudflared ]]; then
        yes_to 'Install the missing Arch cloudflared package?' || die 'Install cloudflared and rerun setup.'
        pacman -S --needed cloudflared
    fi
    trusted_path /usr/bin/cloudflared
    pacman -Qk cloudflared >/dev/null || die 'Check the Arch cloudflared package.'
    for dir in /etc/systemd/system /run/systemd/system /usr/lib/systemd/system; do
        absent "$dir/vps-monitor-tunnel.service.d"
    done
    if [[ ! -d $etc/setup ]]; then
        absent "$etc/setup"
        install -d -m 0700 "$etc/setup"
    fi
    trusted_path "$etc/setup"
    [[ $(stat -c %a "$etc/setup") == 700 ]] || die 'Unsafe setup directory.'
    if [[ -f $etc/setup/state.json ]] &&
        jq -e --arg h "$host" '.Host==$h and .Verified==true' "$etc/setup/state.json" >/dev/null &&
        systemctl is-active --quiet vps-monitor-tunnel.service &&
        "$runner" setup verify; then
        echo 'Dashboard still reachable. Continuing without a new Cloudflare token.'
        "$runner" setup enroll
        return
    fi
    if [[ ! -f $etc/setup/state.json ]]; then
        absent "$units/vps-monitor-tunnel.service"
        absent /usr/lib/systemd/system/vps-monitor-tunnel.service
        absent /run/systemd/system/vps-monitor-tunnel.service
        absent "$etc/setup/tunnel.token"
    fi
    if [[ ${mode:-} == setup ]]; then printf '\n[3/3] '; fi
    printf 'Connect %s to Cloudflare\n' "$host"
    token_prompt
    [[ -n $token ]] || die 'No API token supplied. Resume with sudo vps-monitor setup'
    if ! printf '%s' "$token" | "$runner" setup publish; then
        unset token
        printf '\nPublic setup incomplete. Revoke the temporary token.\n' >&2
        printf 'Resume with  sudo vps-monitor setup\n' >&2
        exit 1
    fi
    unset token
    echo 'HTTPS verified. Revoke the temporary API token in Cloudflare now.'
    "$runner" setup enroll
}

settings() {
    local option scratch candidate
    [[ -t 0 && -t 1 ]] || die 'Use an interactive administrator terminal.'
    echo 'Enable one integration. Existing credentials and integrations are never replaced.'
    read -r -p '1 Slack, 2 agent, 3 protected reports, 4 encrypted backups, Enter to cancel: ' option
    [[ -n $option ]] || return 0
    scratch=$(mktemp -d /run/vps-monitor-settings.XXXXXXXX)
    cd "$scratch"
    trap 'rm -f -- daily.webhook incident.webhook agent.json agent.token; rmdir "$PWD"' EXIT
    case "$option" in
        1)
            jq -e '.slack==false' <<< "$info" >/dev/null || die 'Slack already enabled.'
            absent "$etc/daily.webhook"
            absent "$etc/incident.webhook"
            ask_slack
            yes_to 'Enable real Slack delivery and restart the monitor service?' || die 'Cancelled.'
            candidate_config
            sed -i '/^\[slack\]$/,/^\[/s/^enabled = false$/enabled = true/' "$candidate"
            "$runner" setup inspect --config "$candidate" | jq -e '.slack==true' >/dev/null
            write_slack
            commit_config "$candidate"
            systemctl restart vps-monitor.service
            ;;
        2)
            jq -e '.users==false' <<< "$info" >/dev/null || die 'User monitoring already configured.'
            absent "$agentetc"
            absent "$etc/users.token"
            ask_agent
            yes_to 'Add agent to the dedicated socket group and enable its timer?' || die 'Cancelled.'
            candidate_config
            printf '\n[users]\nservices = ["engine"]\ncontainers = []\n' >> "$candidate"
            "$runner" setup inspect --config "$candidate" >/dev/null
            write_agent
            commit_config "$candidate"
            systemctl --quiet enable --now vps-monitor-users.service
            agent_manager daemon-reload
            agent_manager enable --now vps-monitor-agent.timer
            echo 'Verify the next agent sample after group membership refresh.'
            ;;
        3)
            trusted_path /var/lib/vps-monitor-reports
            yes_to 'Reconcile existing reports every five minutes?' || die 'Cancelled.'
            systemctl start vps-monitor-reconcile.service
            check_backup_inventory
            systemctl --quiet enable --now vps-monitor-reconcile.timer
            ;;
        4)
            ask_backup
            yes_to 'Enroll encrypted backups and enable pruning after the first successful backup?' || die 'Cancelled.'
            install -d -m 0700 -o "$name" -g "$name" "$dest"
            as_monitor db enroll "$state" "$recipient"
            systemctl start vps-monitor-backup.service
            systemctl --quiet enable --now vps-monitor-backup.timer vps-monitor-prune.timer
            ;;
        *) die 'Invalid selection.' ;;
    esac
}

installed() {
    [[ $EUID == 0 && -f /etc/arch-release && -d /run/systemd/system ]] || die 'Use the installed command on Arch Linux.'
    runner="$lib/vps-monitor"
    exec 9>/run/vps-monitor-install.lock
    flock -n 9 || die 'Another install is running.'
    inventory
    case "${1:-}" in
        uninstall) shift; uninstall_monitor "$@" ;;
        doctor) summary; echo 'Local configuration and service account checks passed.' ;;
        status) summary; as_monitor status --config "$etc/config.toml" ;;
        settings) settings ;;
        setup)
            summary
            if [[ ${2:-} == --preview ]]; then return; fi
            [[ -t 0 && -t 1 ]] || die 'Use an interactive administrator terminal.'
            resume_local
            publish_dashboard ;;
        *) die 'Unknown action.' ;;
    esac
}

main() {
    if [[ ${1:-} == --installed ]]; then shift; installed "$@"; return; fi
    mode=${1:-setup}
    [[ $mode == setup || $mode == --advanced || $mode == --preview ]] || die 'Expected setup, --preview or --advanced.'
    trap 'printf "Installer failed at line %s (exit %s).\n" "$LINENO" "$?" >&2' ERR
    set -E
    preflight
    if [[ $mode == --preview ]]; then echo 'Fresh installation. Local monitoring and the dashboard will be installed.'; return; fi
    if [[ $mode == --advanced ]]; then configure
    else
        [[ -t 1 ]] || die 'Use an interactive administrator terminal.'
        minimal_config
    fi
    if ! command -v jq >/dev/null; then
        yes_to 'Install missing jq from the configured Arch repositories?' || die 'jq is required.'
        pacman -S --needed jq
    fi
    write_files
    activate
    if [[ $mode == setup ]]; then
        runner="$lib/vps-monitor"
        publish_dashboard
    fi
}
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
