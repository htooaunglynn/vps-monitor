#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
fail() { printf 'transport: %s\n' "$1" >&2; exit 1; }

[[ $# == 2 && $1 == /* && $2 == /* ]] || fail 'expected absolute socket and token file paths'
[[ -S $1 && -f $2 ]] || fail 'socket or credential unavailable'
mode=$(stat -Lc '%a' -- "$2") || fail 'cannot inspect credential'
(( (8#$mode & 037) == 0 )) || fail 'unsafe credential permissions'
token=$(head -c 258 -- "$2") || fail 'credential unavailable'
[[ $token =~ ^[A-Za-z0-9._~-]{32,256}$ ]] || fail 'invalid credential'
sample=$(head -c 16385) || fail 'cannot read sample'
(( ${#sample} > 0 && ${#sample} <= 16384 )) || fail 'invalid sample size'
observed=$(jq -esr 'if length == 1 then .[0].observed_at | fromdateiso8601 else error("sample") end' <<< "$sample" 2>/dev/null) || fail 'invalid sample'

for attempt in 1 2; do
    if (( attempt == 2 )); then
        sleep 1
        now=$(date +%s)
        (( now / 300 == observed / 300 )) || break
    fi
    # Keep the credential off the command line and disable curl configuration and proxies.
    if code=$(printf %s "$sample" | curl -q --silent --noproxy '*' --unix-socket "$1" --max-time 5 \
        --header @<(printf 'Authorization: Bearer %s\n' "$token") \
        --header 'Content-Type: application/json' --data-binary @- \
        --output /dev/null --write-out '%{http_code}' \
        http://localhost/api/v1/ingest/system); then
        case $code in
            204) exit 0 ;;
            5??|429) ;;
            *) fail "sample rejected (HTTP $code)" ;;
        esac
    fi
done
fail 'delivery unavailable'
