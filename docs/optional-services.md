# Optional service rollout

Keep these units disabled during the [v0.1 trial](step-1e.md). Validate one module at a time on an authorized host. Use the exact attested bundle for the reviewed commit. Install system units from the bundle as administrator-controlled files. Use the dedicated service account and the existing private state directory. Preserve a consistent stopped copy of **all** databases and the matching old binary before starting the new writer. The writer upgrades the system schema to 3 on startup. An older writer needs its matching database copy.

## Dashboard

Set the optional [web configuration](../deploy/config.example.toml) in the private TOML file after approving the exact HTTPS origin and matching lowercase DNS host. No path, slash, port or wildcard is accepted. The first successful initialization binds auth.sqlite to that identity. A change requires a separate recovery plan. Verify the hostname before enrollment.

The dashboard unit runs `vps-monitor dashboard --config /etc/vps-monitor/config.toml` on 127.0.0.1:8080. It needs the initialized host database and a separate systemd runtime directory. Check that an anonymous overview request with the approved Host returns 401, a wrong Host returns 403 and the ingestion and control routes return 404. Check that the local service UID cannot issue administrator requests. Keep the tunnel disabled through these checks. Follow the [publication gates](step-2d.md) before exposing any route.

Use a private administrator console and the installed system curl. The following read lists pending keys through the UID 0 control socket. Never forward this socket or log its responses.

```bash
sudo /usr/bin/curl -q --fail --silent --show-error --max-time 4 --noproxy '*' \
  --unix-socket /run/vps-monitor-dashboard/control.sock \
  --json '{"Action":"pending"}' http://localhost/
```

Use the same POST with an Action of invite, pending, list, approve, reject, revoke, logout-all or recover. Include the full ID field for approve, reject and revoke. Keep the five-minute invitation private. Match the pending identifier on the registering device before approval. Recovery revokes approved and pending keys and clears old sessions, challenges and invitations. Test on a disposable identity first.

Review a specific open incident with an empty POST to /review/ID on that socket, using the numeric alert ID. A malware review requires a later complete clean scan for recovery. A memory pressure review applies only to fresh agent evidence without a positive finite maximum. No review request belongs on the web listener.

## Protected signals

The reconcile timer invokes `vps-monitor reconcile --config /etc/vps-monitor/config.toml` every five minutes. It imports the [four job reports](architecture.md#phase-3a-job-reports) and a services.json summary in the same root-owned report directory. Use atomic replacement and the same owner, group and permissions for each summary. The service reads summaries only. Do not schedule additional scans.

```json
{"observed_at":"2026-01-01T00:00:00Z","ssh":"active","ufw":"Status: active","fail2ban":"unknown"}
```

Use actual UTC observations. SSH and Fail2ban accept active, failed, inactive or unknown. UFW accepts Status: active, Status: inactive or unknown. Future or stale summaries cannot recover an incident. Missing inputs show unknown. Validate each protected producer against the existing job outputs and record measured deadlines before enabling the timer. Review `network_interface` separately on the host. Omission leaves network rates unavailable.

## Advisory workloads

1. Reserve a dedicated vps-monitor-users group for socket access. Only the agent needs membership besides the receiver. Keep the agent outside the vps-monitor group. Confirm it cannot traverse the private state or system credential directories.
2. Install the administrator-controlled user collector files under /usr/local/lib/vps-monitor/user. Rename agent-metrics.sh to metrics.sh there. Keep send.sh executable and memory.jq readable. Place the reviewed JSON selection at /etc/vps-monitor-agent/agent.json. Use a root-owned directory accessible only to the agent group. Match the configured server alias and the exact lists of alias keys in the [users section](../deploy/config.example.toml). Reserve engine for docker.service.
3. Provision a distinct random 32-byte unpadded base64url credential. Give agent its own 0400 agent.token in that directory. Provision the matching verifier copy at /etc/vps-monitor/users.token owned by root with group vps-monitor and mode 0640. Never reuse the system token. Rotate both copies together with the timer stopped and restart the users receiver.
4. The system users unit runs `vps-monitor users --config /etc/vps-monitor/config.toml`. Check the dedicated /run/vps-monitor-users directory (0750) and ingest.sock (0660). Install vps-monitor-agent.service and its timer as **user units** for agent only. Verify an accepted slot, an isolated denial with the wrong UID, logout behavior, cgroup limits and the independent age indicator. Do not enable lingering without a separate decision.

## Backup and reversal

Stop writers while enrolling new stores. Run `vps-monitor db enroll DIR AGE_PUBLIC_RECIPIENT` as the service account using the approved public recipient. This adds discovered stores and clears previous verification when coverage changes. It rejects key replacement, missing enrolled stores and mixed test and operational identities. Start with a fresh verified backup and an [offline restore](offline-restore.md). Repeat enrollment after adding a store. Verify independent destination mounting and the heartbeat alias before enabling their timers.

On failure, stop optional timers first, then the corresponding services. Remove the new web route if it was enabled. Preserve evidence, disable outbound delivery and follow [rollback](rollback.md) for the complete matching revision and data. Reconcile pending messages before restarting delivery.
