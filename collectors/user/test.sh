#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
source ./metrics.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
uid=1234
root=$tmp/cgroup
membership=$tmp/membership
runtime=$tmp
slice=$root/user.slice/user-1234.slice
mkdir -p "$slice"
echo '0::/user.slice/user-1234.slice/user@1234.service/app.slice/private.service' > "$membership"
echo 4096 > "$slice/memory.current"
echo max > "$slice/memory.high"
echo 8192 > "$slice/memory.max"
echo 6144 > "$root/user.slice/memory.max"
echo max > "$root/user.slice/memory.high"
echo 12 > "$slice/memory.swap.current"
echo max > "$slice/memory.swap.max"
echo max > "$root/user.slice/memory.swap.max"
echo 'some avg10=1.25 avg60=2.00 avg300=0.00 total=12
full avg10=0.00 avg60=0.00 avg300=0.00 total=0' > "$slice/memory.pressure"
printf 'oom 3\noom_kill 1\n' > "$slice/memory.events"
config=$(validate_config < ../../deploy/agent.example.json)
for invalid in '.services.engine="--all"' '.containers.worker="../other"' '.token="PRIVATE"' '.server_id="bad name"'; do
    if jq "$invalid" <<< "$config" | validate_config > "$tmp/invalid"; then exit 1; fi
    [[ ! -s $tmp/invalid ]]
done
timeout() {
    case "$*" in
        '2s systemctl --user show --property=LoadState,ActiveState,NRestarts -- docker.service')
            echo 'ActiveState=active
LoadState=loaded
NRestarts=4
ExecStart=PRIVATE' ;;
        "3s env -i PATH=/usr/bin:/bin HOME=/nonexistent DOCKER_CONFIG=/nonexistent docker --host unix://$runtime/docker.sock info --format {{json .SecurityOptions}}")
            echo '["name=rootless"]' ;;
        "3s env -i PATH=/usr/bin:/bin HOME=/nonexistent DOCKER_CONFIG=/nonexistent docker --host unix://$runtime/docker.sock inspect --type container --format {{.State.Status}} {{.RestartCount}} example-worker")
            echo 'running 2' ;;
        *) return 1 ;;
    esac
}
collect null > "$tmp/result"
jq -e -s 'length==1 and (.[0] | .source=="users" and .memory.current_bytes==4096 and
    .memory.high_bytes=="max" and .memory.max_bytes==6144 and .memory.swap_current_bytes==12 and
    .memory.swap_max_bytes=="max" and .memory.pressure.some.avg10==1.25 and
    .memory.oom==3 and .memory.oom_kill_delta==null and
    .services==[{alias:"engine",state:"active",restarts:4}] and
    .docker=={state:"active",containers:[{alias:"worker",state:"running",restarts:2}]})' "$tmp/result" >/dev/null
if grep -Eq 'PRIVATE|private.service|docker.service|example-worker|1234' "$tmp/result"; then exit 1; fi

source ./send.sh
state=$tmp/state
credential=$tmp/token
socket=$tmp/mock.sock
printf '%043d\n' 1 > "$credential"
chmod 400 "$credential"
# Emulate GNU stat and curl on developer machines without Linux.
stat() {
    case "$3" in
        "$credential") echo "$uid:$mode";;
        "$slice") echo "$identity_fixture";;
        *) return 1;;
    esac
}
curl() {
    [[ "$*" != *"$(cat "$credential")"* && $1 == -q && "$*" == *"--unix-socket $socket "* &&
       "$*" == *"http://localhost/api/v1/ingest/users" ]] || return 1
    [[ $(cat) == "Authorization: Bearer $(cat "$credential")" ]] || return 1
    while [[ $1 != --data-binary ]]; do shift; done
    printf '%s' "$2" > "$tmp/sent"
    echo "$response"
}
identity_fixture=1:2
response=204
mode=644
if sample_and_send; then exit 1; fi
[[ ! -e $tmp/sent ]]
mode=400
chmod 600 "$credential"
printf 'bad\nInjected: PRIVATE\n' > "$credential"
if sample_and_send; then exit 1; fi
[[ ! -e $tmp/sent ]]
printf '%043d\n' 2 > "$credential"
sample_and_send
printf 'oom 5\noom_kill 2\n' > "$slice/memory.events"
response=403
if sample_and_send; then exit 1; fi
response=201
sample_and_send
jq -e '.memory.oom_delta==2 and .memory.oom_kill_delta==1' "$tmp/sent" >/dev/null
identity_fixture=1:3
sample_and_send
jq -e '.memory.oom_delta==null' "$tmp/sent" >/dev/null
echo -9 > "$slice/memory.current"
echo 'some avg10=101.00 avg60=0.00 avg300=0.00 total=1' > "$slice/memory.pressure"
rm "$root/user.slice/memory.max"
printf 'oom 1\noom_kill bogus\n' > "$slice/memory.events"
unit_status() { echo PRIVATE; return 1; }
docker_query() { echo '["name=apparmor"]'; }
sample_and_send
jq -e '.memory | .current_bytes==null and .max_bytes==null and .pressure.some==null and
    .oom_delta==null and .oom_kill==null' "$tmp/sent" >/dev/null
jq -e '.docker.state=="unknown" and .docker.containers[0].state=="unknown" and
    .services[0].state=="unknown"' "$tmp/sent" >/dev/null
echo '0::/user.slice/user-12345.slice' > "$membership"
collect null | jq -e '.memory==null' >/dev/null
echo 'agent fixtures passed'
