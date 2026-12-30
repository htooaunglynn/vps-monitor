#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
unset CPU_ROW AVAILABLE ROW DF_STATUS HEADER
export PROC_ROOT="$tmp" SERVER_ID=fixture-host PATH="$tmp:$PATH"

# Advance only the fixture clock between CPU reads.
cat > "$tmp/sleep" <<'SH'
#!/usr/bin/env bash
[[ $* == 1 ]] && cp "$PROC_ROOT/next" "$PROC_ROOT/stat"
SH
cat > "$tmp/df" <<'SH'
#!/usr/bin/env bash
[[ $LC_ALL == C && $* == '-B1 --output=used,avail,target /' ]] || exit 2
printf '%s\n%s\n' "${HEADER-Used Avail Mounted on}" "$DISK_ROW"
exit "${DF_STATUS:-0}"
SH
chmod +x "$tmp/sleep" "$tmp/df"

normal='cpu 130 12 60 520 50 7 10 11 20 2'
check() {
    local name=$1 expected=$2
    printf 'cpu 100 10 50 400 20 5 7 8 0 0\ncpu0 0 0\n' > "$tmp/stat"
    printf '%s\n' "${CPU_ROW-$normal}" > "$tmp/next"
    printf 'MemTotal: 8192 kB\nMemFree: 0 kB\nMemAvailable: %s kB\n' "${AVAILABLE-3072}" > "$tmp/meminfo"
    export DISK_ROW="${ROW-8700 1300 /}"
    if bash collectors/system/metrics.sh > "$tmp/out" 2> "$tmp/err"; then
        if [[ $expected != failure && ! -s $tmp/err ]] &&
            jq -es --argjson available "$expected" '
              length == 1 and (.[0] |
                (.observed_at | fromdateiso8601 > 0) and
                . == {schema_version:1, server_id:"fixture-host", source:"system",
                      observed_at:.observed_at, cpu_percent:25, mount:"/",
                      memory_total_bytes:8388608, memory_available_bytes:$available,
                      disk_used_bytes:8700, disk_available_bytes:1300})
            ' "$tmp/out" >/dev/null; then
            echo "PASS $name"
            return
        fi
    elif [[ $expected == failure && ! -s $tmp/out && -s $tmp/err ]]; then
        echo "PASS $name"
        return
    fi
    echo "FAIL $name" >&2
    exit 1
}

check normal 3145728
AVAILABLE=1 check low-memory 1024
CPU_ROW='cpu 99 12 60 520 50 7 10 11 20 2' check cpu-reset failure
CPU_ROW='cpu 100 10 50 400 20 5 7 8' check cpu-no-progress failure
AVAILABLE=8193 check impossible-memory failure
AVAILABLE='' check missing-value failure
ROW='0 0 /' check zero-capacity failure
HEADER='Size Used Mounted on' check wrong-columns failure
ROW='bad 1300 /' check malformed-df failure
ROW='8700 1300 /home' check wrong-mount failure
DF_STATUS=1 check failed-df failure
