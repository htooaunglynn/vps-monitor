# Dashboard setup and rollback

Use a private administrator console and a reviewed release containing the [wizard](../README.md#one-command-installation). Keep the previous binary, configuration, service units and a verified consistent backup before upgrading. Run the VM trial on an isolated Arch host first. Never publish a test authentication server.

## Before setup

- Choose a permanent, unused hostname in an active Cloudflare zone. Check certificate coverage, wildcard records, Workers, route precedence and shared tunnels. Preserve website, email, SSH and firewall configuration.
- Verify the release provenance independently. The release installer requires a root-owned staging directory matching `/var/tmp/vps-monitor.????????` with mode 0700. Use `--preview` to inspect the host first. The installed equivalent is `sudo vps-monitor setup --preview`.
- A compatible host needs the original administrator-owned files, service identity, matching dashboard unit and standard database location. The wizard keeps existing settings and uses the installed service binary. Unknown partial installs, nonstandard storage or changed identities require [upgrade review](step-1e.md#2-existing-installation-only). The wizard does not migrate old binaries.
- If local monitoring alone is sufficient, select `--advanced` during a fresh installation and skip the dashboard. The optional integrations have [separate prerequisites](optional-services.md).

## Authorize and verify

1. In a private VPS terminal, run `sudo vps-monitor setup`. Enter a hostname such as `monitor.example.org` without `https://`. The wizard creates the DNS record.
2. At the hidden token prompt, type `?` and press Enter. Copy the entire URL starting with `https://dash.cloudflare.com/`, including any wrapped lines. Paste it into your **browser address bar**. You can also run `vps-monitor setup template` in another terminal to print it again.
3. Select the Cloudflare account that owns the domain. If the [prefilled link](https://developers.cloudflare.com/fundamentals/api/how-to/account-owned-token-template/) is missing, open [Cloudflare](https://dash.cloudflare.com/) and search for **Account API tokens**. You can also go to **Manage account → Settings → Access management → Account API tokens**. Select **Create Token → Custom token → Get started**. If you cannot create one, check [account token permissions](https://developers.cloudflare.com/fundamentals/api/get-started/account-owned-tokens/).
4. Name the token **VPS Monitor setup**. Check all five entries, even when the form was prefilled.

| Scope | Permission | Access |
|---|---|---|
| Account | Cloudflare Tunnel | Edit |
| Zone | Zone | Read |
| Zone | DNS | Edit |
| Zone | Cache Rules or Cache Settings | Edit |
| Zone | Single Redirect or Dynamic Redirect | Edit |

5. In **Zone Resources**, include only the parent zone, such as `example.org` for `monitor.example.org`. Tunnel Edit applies across the account. Choose a short expiry that covers the setup. Select **Continue to summary → Create Token**.
6. Copy the secret value shown once. Return to the terminal and paste **only the token** at the hidden prompt. Press Enter. No characters appear as you paste. Keep it out of chat, command arguments and logs.
7. Revoke the temporary token on the **Account API tokens** page after success or failure. The tunnel connector uses a separate credential.

An HTTP 400 means Cloudflare rejected the request. RC.6 does not show which GET failed. Verify the token value, account, zone scope and all five permissions. In this checkout the error includes the operation and a numeric API code when available. Share only that diagnostic if you need help.

Setup creates a dedicated [remotely managed tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel-api/), a restricted connector and a deny fallback. It appends a hostname-specific [cache bypass](https://developers.cloudflare.com/cache/how-to/cache-rules/create-api/) and [HTTPS redirect](https://developers.cloudflare.com/rules/url-forwarding/single-redirects/create-api/) before creating a proxied CNAME. It preserves unrelated rules. It refuses to take over a manually created record or a shared tunnel. The connector needs outbound connectivity on port 7844 and a cloudflared build supporting [token files](https://developers.cloudflare.com/tunnel/reference/run-parameters/).

Verify the sign-in page, HTTPS redirect, private cache behavior and denied public administration and ingestion independently using the [publication checklist](step-2d.md). The wizard probes from the VPS. It cannot prove independent reachability or a successful browser sign-in.

If encrypted backups are enabled, adding the dashboard or protected reports changes the backup inventory. The wizard checks the inventory and can enroll the new stores with the existing public age recipient. Verify the next backup before pruning.

## Create a passkey

On an installed dashboard, run `sudo vps-monitor setup enroll` in a private VPS terminal. Open the displayed invitation URL in your browser and enter the five-minute code. **Create passkey** requests this device’s authenticator. On a Mac, use Safari with Apple Passwords enabled. macOS chooses the provider and asks for Touch ID or another available verification method. Choose **Use a phone or security key** for an external authenticator.

Once the browser starts registration the code is consumed. If you cancel the prompt, rerun enrollment. Compare the full ID displayed by the browser with the pending ID in the terminal before approving it. Then sign in separately.

## DNS verification and retries

The installer creates a proxied CNAME automatically. A healthy connector confirms the tunnel connection. The public checks also require DNS resolution, HTTPS, a safe redirect, private cache headers and blocked administrative routes. If verification fails, the installer withdraws only a newly published record it can still identify as its own. The tunnel and rules remain for a retry.

Revoke the temporary API token after each attempt. Keep the setup state and leave the tunnel name and DNS record alone. Run `sudo vps-monitor setup` with a fresh token to retry. A manually created CNAME can cause an ownership conflict.

In this checkout, new tunnel names include the dashboard hostname and a unique suffix. New rules describe the cache bypass and HTTPS redirect. Existing RC.5 resources keep their original names. Type `?` at the token prompt to print the full URL if the terminal link does not open. Public verification allows up to three minutes and reports the last failing request on timeout.

## Resume or recover

| Symptom | Action |
|---|---|
| Interrupted after local installation | Run `sudo vps-monitor doctor`, check collection freshness, then rerun `sudo vps-monitor setup`. With an older binary, relaunch the verified release installer. |
| API denied or limited | Review the account, zone, permissions and rule limits. Wait for the provider retry window. Use a fresh temporary token if needed. |
| Connector unavailable | Check `vps-monitor-tunnel.service`, the Arch package and outbound connectivity. Leave shared connectors unchanged. |
| DNS result unknown | Check the exact record, ownership comment and tunnel target against administrator-only setup state. Resume with the same state. Never remove the state file to force a new installation. |
| Invitation expired | Rerun setup. A healthy verified installation rechecks public access and skips Cloudflare authorization. An existing pending key requires its exact browser ID. Reject an unrecognized or abandoned key using the [local controls](optional-services.md) before requesting another invitation. |
| Approved key unavailable | Use the separate [owner recovery process](step-2d.md). Setup never revokes working keys or changes the pinned origin. |

## Uninstall and clean up Cloudflare

Use an installed release containing uninstall. RC.6 and older releases do not have this command. Run `sudo vps-monitor uninstall --preview` to see the directories and Cloudflare identifiers. Save the checklist somewhere private before removal.

Run `sudo vps-monitor uninstall` and type `DELETE` to permanently remove the local service, dashboard, dedicated connector, timers, account, binaries, settings, tokens, databases, passkey registrations and recognized private rollback copies. Any other answer cancels. There is no undo. Shared packages such as cloudflared, independent report producers, offsite backups and the agent account remain intact.

When prompted for Cloudflare removal, choose **No** to clean up manually, or **Yes** and use a fresh temporary token as described above. Automatic cleanup checks the saved ownership information, disconnected tunnel, ingress routes, DNS aliases in the selected zone and matching individual rules. If you reused the tunnel elsewhere, always choose **No**. Cleanup can stop partway through if permissions change. Missing access does not prevent local removal.

For manual cleanup, open [Cloudflare](https://dash.cloudflare.com/). Use the actual hostname and identifiers printed by the wizard. Skip absent records and never delete a whole zone or ruleset.

1. **DNS → Records**. Find the dashboard CNAME. Verify the ID if available, the hostname and the target `<tunnel-id>.cfargotunnel.com` before deleting it.
2. **Caching → Cache Rules**. Delete only the dashboard hostname’s bypass rule. Its reference ends in `_cache`.
3. **Rules → Redirect Rules**. Delete only the HTTP to HTTPS redirect for that hostname. Its reference ends in `_https`.
4. **Networking → Tunnels**. Match the tunnel name and ID. Verify that no other hostname, network or connector uses it before deletion.
5. **Account API tokens**. Revoke the temporary token. Remove the old dashboard passkey from your device’s password manager. Review external archives and any independent report jobs separately.

## Rollback and release evidence

If verification fails after publication, the wizard tries to withdraw only a new DNS record with the matching ID, marker and tunnel target. A timeout or lost permission can leave exposure uncertain. Review the provider immediately. Check wildcard fallback and cached DNS. Follow the [publication rollback procedure](step-2d.md) to disable the dedicated connector and remove only confirmed monitor resources. Rules and a tunnel can remain for a retry. Existing verified DNS records are preserved on later check failures.

The installer retains private configuration copies beside the original before settings changes. Restore the reviewed previous file with root ownership, group vps-monitor and mode 0640, then follow the [rollback guide](rollback.md). Reconcile any activated timers, group membership and credentials separately. Confirm collection continues and unrelated records are unchanged.

Before release, exercise a fresh install, an existing collector, interruption after each external write, rollback and repeat setup on disposable hosts. Verify the token form and effective rules on an authorized zone. Test registration, revocation and separate login on Mac and iPhone. Record results without secrets. Keep live checks pending until observed.
