#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C

proc_root=${PROC_ROOT:-/proc}
server_id=${SERVER_ID-arch-dev}
# Keep counters and converted bytes in the exact integer range of awk and jq.
max_integer=9007199254740991

fail() {
    printf 'metrics: %s\n' "$1" >&2
    exit 1
}

cpu_percent() {
    local first second
    IFS= read -r first < "$proc_root/stat" || return 1
    sleep 1 || return 1
    IFS= read -r second < "$proc_root/stat" || return 1

    # Columns 2-9 already include guest time. Only idle and iowait are idle.
    printf '%s\n%s\n' "$first" "$second" | awk -v limit="$max_integer" '
        $1 != "cpu" || NF < 9 { exit 1 }
        {
            for (i = 2; i <= 9; i++) {
                if ($i !~ /^[0-9]+$/ || $i > limit) exit 1
                if (NR == 1) {
                    start[i] = $i
                    continue
                }
                delta = $i - start[i]
                if (delta < 0) exit 1
                total += delta
                if (i == 5 || i == 6) idle += delta
            }
            if (NR == 2) {
                if (total <= 0 || total > limit) exit 1
                printf "%.17g\n", 100 * (total - idle) / total
            }
        }'
}

memory_bytes() {
    awk -v limit="$max_integer" '
        $1 == "MemTotal:" || $1 == "MemAvailable:" {
            if (NF != 3 || $2 !~ /^[0-9]+$/ || $3 != "kB" || ++seen[$1] > 1) exit 1
            kib[$1] = $2 + 0
        }
        END {
            total = kib["MemTotal:"]
            available = kib["MemAvailable:"]
            if (!seen["MemAvailable:"] || total <= 0 || available > total || total * 1024 > limit) exit 1
            printf "%.0f %.0f\n", total * 1024, available * 1024
        }' "$proc_root/meminfo"
}

disk_bytes() {
    df -B1 --output=used,avail,target / | awk -v limit="$max_integer" '
        NR == 1 { if ($1 != "Used" || $2 !~ /^Avail(able)?$/) exit 1; next }
        {
            if (NF != 3 || $3 != "/" || $1 !~ /^[0-9]+$/ || $2 !~ /^[0-9]+$/) exit 1
            if ($1 > limit || $2 > limit || $1 + $2 <= 0) exit 1
            printf "%.0f %.0f\n", $1, $2
        }
        END { if (NR != 2) exit 1 }'
}

[[ $server_id =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}$ ]] || fail 'invalid server alias'
cpu=$(cpu_percent 2>/dev/null) || fail 'invalid CPU sample'
memory=$(memory_bytes 2>/dev/null) || fail 'invalid memory data'
disk=$(disk_bytes 2>/dev/null) || fail 'invalid root disk data'
read -r total available <<< "$memory"
read -r used free <<< "$disk"

# Publish only after every reader and JSON construction have succeeded.
sample=$(jq -cen --arg server "$server_id" --argjson cpu "$cpu" \
    --argjson total "$total" --argjson available "$available" \
    --argjson used "$used" --argjson free "$free" '
    {schema_version:1, server_id:$server, source:"system", observed_at:(now | todateiso8601),
     cpu_percent:$cpu, memory_total_bytes:$total, memory_available_bytes:$available,
     mount:"/", disk_used_bytes:$used, disk_available_bytes:$free}' 2>/dev/null) || fail 'JSON construction failed'
printf '%s\n' "$sample"
