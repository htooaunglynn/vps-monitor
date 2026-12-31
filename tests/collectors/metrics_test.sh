#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
collector=collectors/system/metrics.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin" "$tmp/proc"
export PATH="$tmp/bin:$PATH" PROC_ROOT="$tmp/proc" SERVER_ID=fixture-host

# Advance the fixture exactly when the collector requests its sampling interval.
cat > "$tmp/bin/sleep" <<'SH'
#!/usr/bin/env bash
[[ $# == 1 && $1 == 1 ]] || exit 1
cp "$PROC_ROOT/next" "$PROC_ROOT/stat"
SH
cat > "$tmp/bin/df" <<'SH'
#!/usr/bin/env bash
[[ $LC_ALL == C && $# == 3 && $1 == -B1 && $2 == --output=used,avail,target && $3 == / ]] || exit 1
printf '    Used    Avail Mounted on\n'
cat "$PROC_ROOT/disk" || exit 1
[[ ! -e $PROC_ROOT/df-failed ]]
SH
chmod +x "$tmp/bin/"*

before='cpu 100 10 40 500 20 5 10 1 30 1'
after='cpu 120 15 50 630 40 9 16 6 42 3'
memory=$'MemTotal:       8388608 kB\nMemFree: 32 kB\nMemAvailable:   3145728 kB'
disk='  87000000000   13000000000 /'

sample() {
    printf '%s\ncpu0 1 2 3 4 5 6 7 8\n' "$before" > "$PROC_ROOT/stat"
    printf '%s\n' "$after" > "$PROC_ROOT/next"
    printf '%s\n' "$memory" > "$PROC_ROOT/meminfo"
    printf '%s\n' "$disk" > "$PROC_ROOT/disk"
    bash "$collector" > "$tmp/out" 2> "$tmp/err"
}

reject() {
    if sample || [[ -s $tmp/out || ! -s $tmp/err ]]; then
        echo "FAIL $1 (expected nonzero status, empty stdout and a diagnostic)" >&2
        exit 1
    fi
    echo "PASS $1"
}

sample
jq -es '
    length == 1 and (.[0] |
      (.observed_at | fromdateiso8601 | type == "number") and
      . == {schema_version:1, server_id:"fixture-host", source:"system",
            observed_at:.observed_at, cpu_percent:25,
            memory_total_bytes:8589934592, memory_available_bytes:3221225472,
            mount:"/", disk_used_bytes:87000000000, disk_available_bytes:13000000000})
' "$tmp/out" >/dev/null
echo 'PASS normal sample (25% CPU, guest excluded, exact byte counts)'

memory=$'MemAvailable: 0 kB\nMemTotal: 1024 kB' disk='1024 0 /' sample
jq -e '.memory_available_bytes == 0 and .disk_available_bytes == 0' "$tmp/out" >/dev/null
echo 'PASS zero available memory and full disk'

after='cpu 100 10 40 550 70 5 10 1' sample
jq -e '.cpu_percent == 0' "$tmp/out" >/dev/null
after='cpu 200 10 40 500 20 5 10 1' sample
jq -e '.cpu_percent == 100' "$tmp/out" >/dev/null
echo 'PASS fully idle and fully busy CPU'

after='cpu 99 15 50 630 40 9 16 6 42 3' reject 'CPU counter reset despite rising total'
after="$before" reject 'zero CPU delta'
after='cpu 120 15 50 630 40 9 16' reject 'missing CPU counter'
after='cpu 120 15 bad 630 40 9 16 6' reject 'invalid CPU counter'
before='cpu0 100 10 40 500 20 5 10 1' reject 'missing aggregate CPU'
memory='MemTotal: 1024 kB' reject 'missing MemAvailable'
memory='MemAvailable: 50 kB' reject 'missing MemTotal'
memory=$'MemTotal: 1 kB\nMemAvailable: 2 kB' reject 'impossible memory'
memory=$'MemTotal: 0 kB\nMemAvailable: 0 kB' reject 'zero memory total'
memory=$'MemTotal: 5 MB\nMemAvailable: 2 kB' reject 'wrong memory unit'
memory=$'MemTotal: 5 kB\nMemAvailable: 2 kB\nMemAvailable: 3 kB' reject 'duplicate memory counter'
disk='0 0 /' reject 'zero disk capacity'
disk='10 -1 /' reject 'negative disk bytes'
disk='oops 20 /' reject 'malformed disk bytes'
disk='10 20 /home' reject 'wrong mount'
disk='10 20' reject 'missing mount'
disk=$'10 20 /\n10 20 /' reject 'extra disk row'
disk='9007199254740993 0 /' reject 'disk bytes outside exact integer range'
SERVER_ID='bad alias' reject 'invalid server alias'
touch "$PROC_ROOT/df-failed"
reject 'df failure after valid output'
