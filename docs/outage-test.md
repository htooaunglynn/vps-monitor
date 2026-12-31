# Independent outage test

**Gate** — The owner chooses the receiver and separate alert route and runs the live drill. This checkout has no live host ingestion worker. Wait for trusted host collection writing current system rows to the history database before running the timers. Never seed production rows to make this test pass.

## Prepare two independent check IDs

- Choose an external receiver that accepts empty HTTPS POSTs, returns a direct 2xx, and alerts without relying on the VPS, its tunnel or local Slack worker. Review cost, retention and exposure of source IP and request timing. Use a separate owner-accessible alert path. Configure a five-minute cadence with a **total** missing interval of 15 minutes from last acceptance and recovery on the next acceptance.
- Create distinct production and test IDs. Keep each complete URL in its own private file outside the checkout. The [service template](../deploy/systemd/system/vps-monitor-heartbeat@.service) expects `/var/lib/vps-monitor-heartbeat/{production,test}/receiver.url`. Use a root-controlled parent, channel directories owned by vps-monitor with mode 0700 and individual regular files owned by vps-monitor with mode 0400. Provision via a secret manager. Avoid shell arguments, logs and screenshots of URLs. Do not share or clear attempt files.
- Review the installed binary, history path and configured alias in the unit. Match the alias to the authorized collector. Validate both units on Linux with `systemd-analyze verify vps-monitor-heartbeat@test.service vps-monitor-heartbeat@test.timer` after installation and check `systemd-analyze calendar --iterations=4 '*-*-* *:02/5:00 UTC'`. Expect minutes 02, 07, 12 and so on. Confirm synchronized clocks and five-minute host collection beginning at minute 00. Use separate test and production timer instances. Coordinate test notifications with their recipients.

## Suppress only the test timer

1. On the authorized host, start the temporary test instance with `sudo systemctl start vps-monitor-heartbeat@test.timer`. Confirm two successive **test** acceptances remotely and correlate each with a committed host slot. Confirm the production path is unaffected. Record the latest test acceptance in UTC.
2. Run `sudo systemctl stop vps-monitor-heartbeat@test.timer`. Let any in-flight oneshot finish. Confirm the test timer is inactive and use the final receiver timestamp as T0. Leave production, collection, networking, SSH and security services alone.
3. From a separate device, confirm host slots continue and the receiver sees no test acceptance for three intervals. Expect a critical notification at T0 + 15 minutes. Record actual receiver and independent notification times. An unexpected acceptance, absent alert or delayed alert fails the timing check. Inspect duplicate senders, clock drift, grace settings and routing privately. A missed check-in identifies a reporting gap, without diagnosing its cause.
4. **Even after a failed check**, restart only the test timer with `sudo systemctl start vps-monitor-heartbeat@test.timer`. Wait for a new committed slot and scheduled attempt. Confirm a new test acceptance and recovery notification on the independent route. Record both timestamps and verify production continuity. A local successful exit alone is insufficient.
5. After recording results, retire the temporary receiver check and stop the temporary timer. Revoke its URL. Leave the production check active. Keep only redacted timing, revision and outcome evidence.

For a rehearsal without any provider, run `go test -count=1 -run Heartbeat ./internal/history` from the checkout. The loopback tests cover suppression and resumption. Only an external drill can verify notification delivery.
