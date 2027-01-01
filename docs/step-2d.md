# Phase 2D | Cloudflare Tunnel and real-device verification

**Status — operator instructions only. Publication requires the [production dashboard](optional-services.md) and owner verification.** The [test server](../internal/app/auth.go) uses a separate test database and empty monitoring readers. Its [WebAuthn configuration](../internal/auth/store.go) pins the RP ID to `monitor.test`. Never publish `auth-test`, reuse its credentials or rewrite the Host header to make it work in production.

Use this procedure for [phase 2](implementation-plan.md#4-phase-2--v02-dashboard-and-passkeys), BR-07 through BR-10 and acceptance tests T04–T05. The owner authorizes publication and performs the device checks. The VPS administrator controls the connector, local approval and recovery. This document grants no change authority.

## 1. Go or stop

Proceed only when every item is confirmed. Record the previous state privately before changing anything.

- [ ] The owner approves public access to the login shell through Cloudflare, which handles browser traffic. The [proposed origin](architecture.md#enrollment-login-and-recovery) is `https://monitor.htooaunglynn.uk` and the RP ID is `monitor.htooaunglynn.uk`. Confirm the exact pair before enrollment. If the owner chooses private access or another hostname, stop and revise the design and tests.
- [ ] A reviewed, installed production revision uses that exact HTTPS origin, Host and RP ID. It has separate production storage, approved-key checks, local-only administration and working operational readers. Record the installed command paths and arguments for invitation, pending, approval, rejection, revocation, forced logout and recovery. The current test CLI is unsuitable.
- [ ] Verify a working independent SSH or provider-console recovery path. Keep it open. Rehearse recovery in isolation. Confirm a consistent backup, tested restore, previous compatible release and a way to invalidate restored credentials and sessions.
- [ ] Record the current collection slot and delivery queue status. Check existing website, mail DNS, SSH access, tunnel routes, replicas, wildcard matches, cache rules and firewall policy. Identify the exact account, zone, hostname and change owner. Stop on a hostname conflict or unclear shared infrastructure. Preserve existing website, mail and SSH records.
- [ ] On the VPS, check `ss -ltn 'sport = :8080'`. Only `127.0.0.1:8080` may listen. Check provider and host rules for IPv4 and IPv6. Keep SSH-only inbound policy. No new inbound port, port forwarding or public origin address is needed.
- [ ] Verify the separate [web, ingestion and control boundaries](architecture.md#6-interfaces-and-identity) locally. Run the [browser suite](../README.md#phase-2c-browser-checks) in an isolated checkout with a free port. Require integration evidence that even valid local credentials cannot reach ingestion or control over TCP. Never send those credentials through Cloudflare.
- [ ] Run the anonymous checks in section 3 locally before publication. Confirm the listener returns the expected application responses. Agree on a rollback operator and window.

## 2. Authorized operator procedure

This path assumes a dedicated, remotely managed tunnel on the same VPS. If an existing connector is shared, identify every service and replica first. Never replace a shared service, overwrite its configuration or add a loopback route that could land on another machine.

1. Verify outbound connectivity to the [Cloudflare tunnel destinations](https://developers.cloudflare.com/tunnel/configuration/) on port 7844, UDP for QUIC and TCP for HTTP/2. If blocked, stop for a separate network review. Leave inbound rules alone.
2. In **Networking → Tunnels**, follow [Cloudflare's setup guide](https://developers.cloudflare.com/tunnel/get-started/) to create the approved named tunnel. Install a reviewed `cloudflared` build for the VPS architecture outside the checkout. Run it under a dedicated unprivileged identity with access to the web listener only. Deny access to the database, application credentials, Unix sockets, Docker and developer files. Keep the [tunnel token](https://developers.cloudflare.com/tunnel/reference/tunnel-tokens/) in protected service credentials, out of command history, process arguments, logs and Git. Verify the intended connector is healthy and survives a normal service start.
3. Confirm edge certificate coverage for the exact hostname and an HTTPS-only policy scoped to it. Configure [Bypass cache](https://developers.cloudflare.com/cache/how-to/cache-rules/settings/) for the entire monitor hostname. Check effective rule order, Workers and transforms for caching or header overrides. Preserve Host, Origin, cookies, query strings and CSRF headers. Keep request bodies and sensitive headers out of logs.
4. **Publication boundary.** Reconfirm authorization for both the route and DNS. Saving a [published application route](https://developers.cloudflare.com/tunnel/concepts/routing/) in the dashboard creates a DNS record. Under the selected tunnel choose **Routes → Add route → Published application**. Enter only the approved hostname, leave the path unrestricted for that hostname and set the service to `http://127.0.0.1:8080`. Do not add wildcard hosts, SSH, socket routes, admin services or a general fallback. Save once.
5. Verify the resulting proxied DNS record targets the intended tunnel subdomain. Do not add a duplicate or point at the VPS IP. Check the change against the baseline. Immediately run the external checks below before entering any invitation.

## 3. Anonymous checks before enrollment

Use a clean shell without credentials. Set `host` to the confirmed hostname. Run the block first on the VPS with `mode=local`, then on an independent network with `mode=external`. The local request supplies the approved Host to the loopback listener. The external request uses normal TLS validation. The example prints only status and cache indicators.

```bash
(
  set -eu
  : "${host:?Set the approved hostname}" "${mode:?Set local or external}"
  case "$mode" in
    local) base=http://127.0.0.1:8080 ;;
    external) base="https://$host" ;;
    *) exit 2 ;;
  esac
  probe() {
    printf '%s %s  ' "$1" "$2"
    curl -q --silent --show-error --max-time 10 --noproxy '*' \
      --header "Host: $host" --request "$1" --output /dev/null \
      --write-out '%{http_code}  %header{cache-control}  %header{cf-cache-status}\n' \
      "$base$2"
  }
  probe GET /login/
  probe GET /overview/
  for route in auth/session overview alerts notifications/history audit-logs; do
    probe GET "/api/v1/$route"
  done
  probe POST /api/v1/ingest/system
  probe POST /api/v1/control/auth/approve
  probe POST /api/v1/auth/invite
  probe GET /healthz
)
```

Use curl 7.84 or newer for the header output. Compare each result with the table. Stop on any unexplained discrepancy. A connector error, challenge page or redirect cannot establish application isolation.

| Check | Required result |
|---|---|
| Login and overview HTML | 200, static shells only. In a signed-out browser, overview returns to sign-in without showing private content. |
| Session and private reads | 401 with no private details. Also verify the configured server's metrics path with `?range=1h` privately. Keep the alias out of shared evidence. |
| Ingestion, control, invitation issuance and local health | 404. The browser may redeem an invitation through registration, never issue one. |
| HTTPS and privacy | Valid certificate, exact hostname, no plaintext app content over HTTP. Repeat requests. Require `no-store` and no cached private response. Inspect cache headers without saving cookies or a HAR. |

## 4. Mac and iPhone acceptance

Use Safari on a physical Mac and iPhone. Record OS and browser versions and use cellular data for one outside-network check. Keep a verified local recovery session available throughout.

1. **Enrollment on Mac.** Issue a single-use invitation locally. At the approved HTTPS origin open `/invitation/`, enter the code within five minutes and verify user presence on the device. Never put the code in a URL. Confirm the new key is pending and cannot log in. Compare the entire displayed ID to the pending entry on the trusted console. Reject any mismatch. Approve the matching entry locally, then sign in separately at `/login/`.
2. **iPhone identity.** Try the approved passkey. If the same credential synchronized, record one approval used on two devices. If a distinct passkey is needed, repeat invitation, pending denial, ID comparison and approval. A new device alone does not prove a second credential.
3. **Both devices.** Verify overview, history, alerts and deliveries. Compare last observation, age, Myanmar time, CPU %, memory and root disk GiB and percentages with a trusted local reading. Check 1h, 24h and 7d. Verify record pagination when available. Check portrait and landscape, narrow text, touch targets, chart labels and Mac keyboard focus. Verify missing slots break lines and stale begins at 15 minutes using known history or isolated fixtures. Never stop real collection to manufacture gaps.
4. **Privacy.** Sign out, use Back, reload and reopen a private page offline. No readings may reappear. Reconnect and repeat anonymous checks after authenticated use. Verify a 24-hour absolute expiry with a naturally aged session or an isolated clock-controlled test. Record which method was used. Do not change the VPS clock.
5. **Revocation and recovery.** With independent access confirmed, revoke a disposable approved credential locally. Verify its existing sessions fail on refresh and a fresh login fails. Revocation of a synced key affects all copies. Verify forced logout on both devices. Rehearse full recovery in an isolated environment unless an owner-approved live reset is scheduled. Recovery invalidates keys, invitations, challenges and sessions. Verify old access fails, then enroll, approve and sign in with a replacement key.
6. **Continuity.** During an approved interruption, stop only a dedicated monitor connector. For a shared connector isolate only the monitor route. Verify the external dashboard is unavailable while at least one new five-minute slot commits locally and the existing Slack dispatcher remains operational. Use normal queue evidence without sending test messages. Restore only the approved monitor path and repeat section 3. Record a route-only drill separately from a connector stop.

## 5. Rollback

Roll back immediately on exposed private data, cache reuse, reachable privileged routes, unexpected DNS changes, broken recovery, failing device login or disruption to existing services.

1. Remove or disable only the new monitor application route. Stop and disable only a newly dedicated connector if needed. Never stop a shared connector, delete a shared tunnel or interrupt SSH, collection, SQLite or Slack.
2. Compare DNS against the saved baseline. Remove only the newly created monitor record if it remains, or restore the exact approved prior state. Check for wildcard fallback. Restore only monitor-specific edge rules after exposure has ended. If private data was cached, block access, invalidate affected entries and verify removal before reopening.
3. Use the independent console to invalidate affected sessions and revoke suspect credentials. Invalidate outstanding enrollment material if compromised. For a leaked tunnel token follow [Cloudflare's rotation and disconnection procedure](https://developers.cloudflare.com/tunnel/reference/tunnel-tokens/) with the connector owner. Coordinate shared infrastructure separately.
4. If the application revision must be reverted, use the reviewed compatible binary and the verified recovery plan. Preserve current data. Reconcile revoked keys, sessions and queued messages before any restored database goes online.
5. Verify externally that the hostname no longer serves the monitor, including through cached DNS. Confirm unchanged website, mail DNS and SSH access, unchanged firewall policy, a new local slot and normal dispatcher state. Keep publication off until the failure is understood and the gates pass again.

## 6. Evidence to retain

Record UTC time, reviewed revision, operator, check, expected and observed result, pass/fail/pending, and the private rollback reference. Separate local tests, external probes, each physical device, synced versus distinct credentials, recovery and continuity. Keep failed or unperformed checks open in the plan. Exclude tokens, invitations, identifiers, raw headers, host inventories, private readings and screenshots containing them.
