#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/metrics.sh"

submit() {
    local payload=$1 token status
    [[ ! -L $credential && -f $credential && $(stat -c '%u:%a' "$credential") == "$uid:400" ]] || return 1
    token=$(cat "$credential") || return 1
    [[ $token =~ ^[A-Za-z0-9_-]{43}$ ]] || return 1
    # Keep the credential off argv. Ignore curlrc, proxies and redirects.
    status=$(printf 'Authorization: Bearer %s\n' "$token" |
        curl -q --silent --noproxy '*' --unix-socket "$socket" --max-time 4 \
          --header @- --header 'Content-Type: application/json' --data-binary "$payload" \
          --output /dev/null --write-out '%{http_code}' http://localhost/api/v1/ingest/users) || return 1
    [[ $status == 2[0-9][0-9] ]]
}

sample_and_send() {
    local slice identity= previous=null payload next
    slice=$(account_slice) || slice=
    if [[ -n $slice ]]; then
        identity=$(stat -c '%d:%i' "$slice") || identity=
    fi
    if [[ -n $identity && -f $state ]]; then
        previous=$(jq -ce --arg id "$identity" 'select(.id==$id)|{oom,oom_kill}' "$state") || previous=null
    fi
    payload=$(collect "$previous") || return 1
    submit "$payload" || return 1
    next=$(mktemp "$state.XXXXXX") || return 1
    if ! jq -c --arg id "$identity" '.memory|{id:$id,oom,oom_kill}' <<< "$payload" > "$next" ||
        ! mv -f "$next" "$state"; then
        rm -f "$next"
        return 1
    fi
}

send_agent() {
    initialize || return 1
    credential=/etc/vps-monitor-agent/agent.token
    socket=/run/vps-monitor-users/ingest.sock
    state=$runtime/vps-monitor-agent.json
    (flock -n 9 && sample_and_send) 9>"$runtime/vps-monitor-agent.lock"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]] && ! send_agent >/dev/null 2>&1; then
    echo 'agent submission failed' >&2
    exit 1
fi
