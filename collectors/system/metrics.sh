#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
proc=${PROC_ROOT-/proc}
server=${SERVER_ID-arch-dev}

fail() {
    printf 'metrics: %s\n' "$1" >&2
    exit 1
}

# Bound decimal input before Bash arithmetic. Eight counters must fit in int64.
number() {
    [[ $1 =~ ^(0|[1-9][0-9]{0,17})$ ]]
}

[[ -n $server ]] || fail 'missing server alias'
read -r -a first < "$proc/stat" || fail 'cannot read CPU counters'
sleep 1 || fail 'sampling interrupted'
read -r -a second < "$proc/stat" || fail 'cannot reread CPU counters'
[[ ${first[0]-} == cpu && ${second[0]-} == cpu ]] || fail 'missing aggregate CPU'

# Guest time is already counted in user and nice.
total=0
idle=0
for i in {1..8}; do
    number "${first[i]-}" && number "${second[i]-}" || fail 'invalid CPU counter'
    delta=$((second[i] - first[i]))
    (( delta >= 0 )) || fail 'CPU counter decreased'
    total=$((total + delta))
    if (( i == 4 || i == 5 )); then
        idle=$((idle + delta))
    fi
done
(( total > 0 )) || fail 'no CPU progress'

mem_total=
available=
while read -r key value unit; do
    case $key in
        MemTotal:|MemAvailable:)
            number "$value" && [[ $unit == kB ]] || fail 'invalid memory value'
            if [[ $key == MemTotal: ]]; then
                mem_total=$value
            else
                available=$value
            fi ;;
    esac
done < "$proc/meminfo" || fail 'cannot read memory'
[[ -n $mem_total && -n $available ]] || fail 'missing memory value'
(( mem_total > 0 && mem_total <= 9223372036854775807 / 1024 && available <= mem_total )) ||
    fail 'impossible memory value'

disk=$(df -B1 --output=used,avail,target /) || fail 'df failed'
mapfile -t lines <<< "$disk"
(( ${#lines[@]} == 2 )) || fail 'invalid df output'
read -r -a columns <<< "${lines[0]}"
[[ ${columns[*]} == 'Used Avail Mounted on' ]] || fail 'unexpected df columns'
read -r used avail mount <<< "${lines[1]}"
number "$used" && number "$avail" && [[ $mount == / ]] || fail 'invalid root disk'
(( used + avail > 0 )) || fail 'zero disk capacity'

observed=$(date -u +%Y-%m-%dT%H:%M:%SZ) || fail 'cannot read clock'
jq -enc --arg server "$server" --arg observed "$observed" \
    --argjson total "$total" --argjson busy "$((total - idle))" \
    --argjson memory "$((mem_total * 1024))" --argjson available "$((available * 1024))" \
    --argjson used "$used" --argjson avail "$avail" '
    {schema_version: 1, server_id: $server, source: "system", observed_at: $observed,
     cpu_percent: (100 * $busy / $total),
     memory_total_bytes: $memory, memory_available_bytes: $available,
     mount: "/", disk_used_bytes: $used, disk_available_bytes: $avail}
' || fail 'cannot encode sample'
