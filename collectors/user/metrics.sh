#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
umask 077

initialize() {
    [[ $EUID != 0 && $(id -un) == agent ]] || return 1
    uid=$EUID
    runtime=/run/user/$uid
    root=/sys/fs/cgroup
    membership=/proc/self/cgroup
    config=$(validate_config < /etc/vps-monitor-agent/agent.json) || return 1
}

validate_config() {
    jq -cse '
      def name: type=="string" and test("^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}\\z");
      def selection: type=="object" and length<=8 and
          all(to_entries[]; (.key|name) and (.value|name));
      select(length==1) | .[0] | select(keys==["containers","server_id","services"] and
        (.server_id|name) and (.containers|selection) and (.services|selection) and
        (.services.engine == null or .services.engine == "docker.service") and all(.services[]; endswith(".service")))'
}

# The user manager and interactive sessions are siblings. Measure their common slice.
account_slice() {
    local line
    [[ -r $membership ]] || return 1
    while IFS= read -r line; do
        case "$line/" in
            "0::/user.slice/user-$uid.slice/"*)
                printf '%s/user.slice/user-%s.slice' "$root" "$uid"
                return ;;
        esac
    done < "$membership"
    return 1
}

read_counter() {
    local value
    if [[ -r $1 ]] && value=$(cat "$1" 2>/dev/null); then
        printf '%s' "$value"
    fi
}

unit_status() {
    timeout 2s systemctl --user show --property=LoadState,ActiveState,NRestarts -- "$1"
}

docker_query() {
    # Pin the user socket and ignore Docker contexts, credentials and remote hosts.
    timeout 3s env -i PATH=/usr/bin:/bin HOME=/nonexistent DOCKER_CONFIG=/nonexistent \
        docker --host "unix://$runtime/docker.sock" "$@"
}

workloads() {
    local kind=$1 alias target result
    jq -r --arg kind "$kind" '.[$kind] | to_entries[] | [.key,.value] | @tsv' <<< "$config" |
    while IFS=$'\t' read -r alias target; do
        result=
        if [[ $kind == services ]]; then
            result=$(unit_status "$target" 2>/dev/null) || result=
        elif [[ $engine == active ]]; then
            result=$(docker_query inspect --type container --format '{{.State.Status}} {{.RestartCount}}' "$target" 2>/dev/null) || result=
        fi
        jq -cn --arg alias "$alias" --arg kind "$kind" --arg result "$result" '
          (if $kind=="services" then
             ($result|split("\n")|map(split("=")|select(length==2)|{key:.[0],value:.[1]})|from_entries)
             | select(.LoadState=="loaded") | [.ActiveState,.NRestarts]
           else ($result|split(" ")) end // []) as $fields |
          (if $kind=="services" then ["active","inactive","failed","activating","deactivating","reloading","maintenance","refreshing"]
           else ["created","running","paused","restarting","removing","exited","dead"] end) as $states |
          {alias:$alias,state:(if ($states|index($fields[0]))!=null then $fields[0] else "unknown" end),
           restarts:($fields[1] | if type=="string" and test("^[0-9]{1,10}\\z") then tonumber else null end)}'
    done | jq -cs .
}

collect() {
    local previous=$1 slice engine=unknown services containers
    slice=$(account_slice) || slice=
    if docker_query info --format '{{json .SecurityOptions}}' 2>/dev/null |
        jq -e 'type=="array" and index("name=rootless")!=null' >/dev/null 2>&1; then
        engine=active
    fi
    services=$(workloads services) || return 1
    containers=$(workloads containers) || return 1
    local memory=null
    if [[ -n $slice ]]; then
        memory=$(jq -cn --arg current "$(read_counter "$slice/memory.current")" \
          --arg swap "$(read_counter "$slice/memory.swap.current")" \
          --arg high "$(read_counter "$slice/memory.high")" --arg parentHigh "$(read_counter "$root/user.slice/memory.high")" \
          --arg max "$(read_counter "$slice/memory.max")" --arg parentMax "$(read_counter "$root/user.slice/memory.max")" \
          --arg swapMax "$(read_counter "$slice/memory.swap.max")" --arg parentSwap "$(read_counter "$root/user.slice/memory.swap.max")" \
          --arg events "$(read_counter "$slice/memory.events")" --arg pressure "$(read_counter "$slice/memory.pressure")" \
          --argjson previous "$previous" -f "$script_dir/memory.jq") || return 1
    fi
    jq -cn --argjson config "$config" --argjson memory "$memory" --argjson services "$services" \
        --arg engine "$engine" --argjson containers "$containers" \
        '{schema_version:1,server_id:$config.server_id,source:"users",observed_at:(now|todateiso8601),
          memory:$memory,services:$services,docker:{state:$engine,containers:$containers}}'
}

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    if ! initialize 2>/dev/null || ! collect null 2>/dev/null; then
        echo 'agent collection failed' >&2
        exit 1
    fi
fi
