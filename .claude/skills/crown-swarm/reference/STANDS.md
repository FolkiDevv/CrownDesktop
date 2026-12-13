# Stands

Local servers and subscriptions for live checks. Never use the owner's subscriptions or servers.

## Test subscription: `script/crown/test-subscription.py`

The repository's own stand for «Серверы» and subscriptions: shadowsocks links with flags, country names, whitelist
keywords and dead servers; subscription headers (traffic, expiry, provider pages, announcements); panel states
(`/sub/expired`, `/sub/devicelimit`, `/sub/placeholders`, ...); `/variant/<n>` to test a refresh. Its docstring is
the manual. It writes a sing-box config for its working servers (`--singbox`), so their pings succeed.

The server host must be a real address of the machine, not `127.0.0.1`: Crown hides loopback servers as a
provider's placeholders. The app runs only in a VM, so serve the stand to the VM.

## Test server in the VM

sing-box with shadowsocks on `127.0.0.1:18388` inside the VM. Its outbound is bound to the VM's physical adapter, so
Crown's TUN does not catch the server's own traffic. Connection log with the address of every proxied connection:
`C:\testvm\server\sing-box.log`.

```bash
"$KIT/testvm/vm-copy" "$KIT/testvm/examples" 'C:\testvm\examples'
"$KIT/testvm/vm-run-interactive" -Wait 'C:\testvm\examples\start-test-server.ps1'
```

Link to import: `ss://YWVzLTEyOC1nY206Y3Jvd24tdGVzdA@127.0.0.1:18388#vm-local`. Port 2080 is free inside the VM.

Under TUN, `strict_route` closes port 53 to every process but the core. The server therefore resolves through DoH
bound to the adapter (`examples/test-server.json`). A server started with an older config shows «Нет ответа» and the
banner «Сервер перестал отвечать» under TUN (#142): restart it with the current config; that banner is then a stand
artifact, not a bug.

## Whitelist stand in the VM (`kit/stands/whitelist/`)

For live checks of «Авто» and whitelists: a subscription on `127.0.0.1:18090` with three ordinary servers and two
whitelist servers on the VM's IPv4, and a switch that makes the network look like a whitelist one.

```bash
"$KIT/testvm/vm-copy" "$KIT/stands/whitelist" 'C:\testvm\stand'
"$KIT/testvm/vm-run-interactive" 'C:\testvm\stand\start-stand.ps1'     # prints links.txt; see the -Wait trap below
"$KIT/testvm/vm-run" 'Get-Content C:\testvm\stand\links.txt'
"$KIT/testvm/vm-run-interactive" -Wait 'C:\testvm\stand\wl.ps1 on'      # on | off | ordinary-off | ordinary-on
```

`wl.ps1 on` stops the ordinary servers and blocks the core's direct probes to the blocked hosts of the check config
with a firewall rule for the core exe (`block-loop.ps1`). Events go to `C:\testvm\stand\events.log`.

- **Connect with «Системный прокси», not TUN.** Under TUN the stand's sing-box loses DNS and every server looks dead.
- **The whitelist servers have other countries than the ordinary ones** on purpose: the home server card shows only
  the country while the ping is fresh, so a switch is visible.
- **`start-stand.ps1` hangs under `vm-run-interactive -Wait`**: the child inherits the output pipe. The stand comes up
  anyway; check it with `vm-run`.
- **A stored check-config copy cannot override the probes in the VM**: UAC is off there, the core runs elevated and
  keeps the check config in memory. That is why the stand emulates whitelists with the firewall.

## Telemetry dev stack (crown-telemetry)

For telemetry, remote changes and support logs. The stack runs on the host and changes nothing system-wide; the app
that talks to it runs only in a VM. The setup below was written for an app on the same machine (`127.0.0.1`): for a
VM, use the host's address that the VM reaches, in the URL, the certificate's SAN and `CROWN_TELEMETRY_DOMAINS`, and
fix this section after the first such run.

**Stack.** A separate worktree of `FolkiDevv/crown-telemetry` (private). Run `dev/gen-secrets.sh`, give `dev/.env`
its own ports and `docker compose -p <name>` so it does not clash with other stands, `docker compose up --build -d`.
Tear down with `down -v --rmi local`.

**TLS.** The core requires an `https://` URL and trusts only the system roots. Put a Node https proxy with a
self-signed certificate (SAN `IP:127.0.0.1`) in front of the ingest port. In a temporary core build only, never
committed, set `sender.Options.RootCAs` from a PEM given in an environment variable, in `newSender`
(`core/crown/telemetry/sender/sender.go`). Build with `CROWN_TELEMETRY_URL=https://127.0.0.1:<proxy>`,
`CROWN_TELEMETRY_DOMAINS=127.0.0.1` and `CROWN_TELEMETRY_KEYS` from `dev/secrets/crown-build.env`.

**A verified pair without a real HWID.** Set `sub_custom_hwid_params = hwid=dev-hwid-0001` and an own subscription
URL ending in `devShortUuid0001`: both match the Remnawave mock. `/v1/events` creates the Device; `/v1/sync` alone
does not.

**Getting sends to run.** The first `SetDevice` after start only remembers subscriptions; the timed send is hourly,
and the queue triggers one only at 500 events. Restarting the app gives the `start` send about a minute later, with
the queue restored from `state.bin`. A second `Crown.exe` launch without `-tray` gives `foreground` once, only while
the window is hidden and outside the one-minute gap.

**Panel.** Send `X-Crown-Panel-Secret` (from `dev/secrets/panel_header_secret`), `Remote-Email: dev@example.org` and
`Origin`. POST `/changes/preview`, take the hidden `token` and `digest`, then POST `/changes/create`. Check results in
Postgres: `remote_changes`, `log_bundles`, `devices`.

Keep the machine model and other device details from the `devices` table out of PRs.
