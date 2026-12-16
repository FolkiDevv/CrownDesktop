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

For live checks and measurements of «Авто» and whitelists: a subscription on `127.0.0.1:18090` with N ordinary
servers (default 3, `-Ordinary 30` for a big group) on ports 18501.. and two whitelist servers on 18601-18602, all on
the VM's IPv4, and a switch that makes the network look like a whitelist one.

```bash
"$KIT/testvm/vm-copy" "$KIT/stands/whitelist" 'C:\testvm\stand'
"$KIT/testvm/vm-run-interactive" 'C:\testvm\stand\start-stand.ps1'   # [-Ordinary 30]; see the -Wait trap below
"$KIT/testvm/vm-run" 'Get-Content C:\testvm\stand\links.txt'
"$KIT/testvm/vm-run-interactive" -Wait 'C:\testvm\stand\wl.ps1 on'    # on | off | ordinary-off | ordinary-on
"$KIT/testvm/vm-run-interactive" -Wait 'C:\testvm\stand\wl.ps1 hang S01'   # hang | down | refuse | ok, servers or ordinary | wl | all
```

The servers are sing-box shadowsocks on `127.0.0.1` (`ordinary.json`, `wl.json`); `relay.py` listens on the public
ports and relays to them. Its modes per server: `ok`; `hang` (accepts and stays silent, open connections go silent
too: a server blocked by whitelists); `down` (port closed, open connections reset: the server process died);
`refuse` (port closed, open connections go on); `noudp` (TCP relays, UDP is dropped: a server whose UDP is blocked);
`blip` (the next n connections are reset). Apart from the modes, `/stall?srv=all&s=9&on=S01` stalls the path to the
servers for 9 s (#219), starting when S01 accepts its next probe (Crown's check), or after `wait` (30 s): the data of the
open connections waits and goes on after it, UDP is dropped, and a connection opened in the stall never gets an answer
(`new=lost`; `new=late` answers it when the stall ends). Every check goes through the relay, so this is also a stall
of the path to the check host. `s=0` ends a stall. Control:
`http://127.0.0.1:18099/mode?srv=S01&m=hang`, `/state`, `/events?since=<unix time>`; every accept and close goes
to `relay.log`, marked `probe` (Crown's URL test) or `client` (the measurement client opens with 1000 bytes).
Port 7777 of any address through a server reaches that server's echo, which answers with the server's code
(`S01`.., `W01`..): a client sees which server carried it.

`wl.ps1 on` puts the ordinary servers `down` and blocks the core's direct probes to the blocked hosts of the check
config with a firewall rule for the core exe (`block-loop.ps1`). Events go to `C:\testvm\stand\events.log`.

- **Connect with «Системный прокси», not TUN.** The stand's servers resolve through DoH bound to the adapter, so TUN
  works for traffic, but `strict_route` closes port 53 to every process but the core: under TUN Crown's UDP check
  (a DNS query through a server) fails for every stand server.
- **The whitelist servers have other countries than the ordinary ones** on purpose: the home server card shows only
  the country while the ping is fresh, so a switch is visible.
- **`start-stand.ps1` hangs under `vm-run-interactive -Wait`**: the child inherits the output pipe. The stand comes up
  anyway; check it with `vm-run`.
- **Each start makes a new password**: after a restart of the stand (another `-Ordinary`), Crown needs the
  subscription again. Stop Crown, remove `C:\crown\config` (copy its logs first) and set it up anew.
- **A stored check-config copy cannot override the probes in the VM**: UAC is off there, the core runs elevated and
  keeps the check config in memory. That is why the stand emulates whitelists with the firewall.

## «Авто» measurements (`kit/stands/autoselect/`)

The baseline of the auto-select type and the comparison for a new one (#203, ADR 0013): the same scenarios, one
command, against any build. Needs the whitelist stand and Crown connected to it through «Авто» with «Системный
прокси» (English UI in the VM):

```bash
"$KIT/testvm/vm-run-interactive" -Wait '(Start-Process C:\crown\Crown.exe -WorkingDirectory C:\crown -PassThru).Id'
"$KIT/testvm/vm-ui" "$KIT/stands/autoselect/crown_ui.py" setup     # subscription from links.txt, System proxy, Connect
bash "$KIT/stands/autoselect/run.sh" s1,s6 "$CROWN_TMP/<issue>/m1" --runs 10 --label "<version, commit, type>"
```

`run.sh` copies `measure.py` to the VM, starts it in the user's session, polls every 30 s, and brings back
`summary.md` (min / median / max per metric, with the build label, Crown's version, the connection mode and the
number of servers) and a JSON per scenario. A run of all scenarios takes about 3 hours: run them in batches of one
VM lock each. The run goes on in the VM if the host shell is lost: `C:\testvm\measure-out\<time>\progress.log`.

| Scenario | Fault | Metrics |
|---|---|---|
| `s1` | the selected server hangs, a neighbour works | time to the first working new TCP connection; first selection change; changes; probes to the hung server |
| `s2` | all ordinary servers hang (`-Ordinary 3` or `30`), whitelist servers work | the same, plus probes until then |
| `s3` | nobody answers, `--duration` (600 s) | probes, selection changes and connections closed by Crown, per minute |
| `s4` | a UDP stream of 20 packets/s, its server hangs | the gap until an answer from another server (90 s at most) |
| `s5` | TCP and UDP on a whitelist server A, the selection goes back to an ordinary B, B hangs | whether the connections on A survive both moves |
| `s6` | one refused connection to the selected server | selection change, long connections dropped, where the next connection goes |
| `s7` | idle, `--duration` | probes per minute |
| `s8` | the VM's adapter off for 5 s | time from the address back to a working connection |
| `s9` | the server of a UDP stream drops UDP (`noudp`), its TCP works | the UDP gap; new UDP flows on that server; long TCP dropped; TCP selection changes |
| `s10` | Connect when the network already blocks: the ordinary servers hang from the first second (`a`: the network check sees an ordinary network; `b`: a whitelist network, `wl.ps1 on`), after a fresh start of Crown (`start`) or a reconnect within one run (`reconnect`) | time from the core start to the first working new TCP connection; selection changes; probes until then; `b`: the check says whitelist, the rules of «Авто» go whitelist, the servers for whitelists go first |
| `s11` | the path to every server stalls for 5, 9 and 15 s (`--stalls`), starting with a check of the selected server; 2 long TCP and a new connection every 2 s | long TCP dropped by Crown; connections Crown closed of a server the selection left (`--close-re`, the line of `crown-auto-selector`; the log names pools, not stand codes); selection changes; a new connection after the stall |

`s1`-`s3` and `s7` run with background traffic and without (`--variant traffic|idle|both`).

- **The client's wait for one connection is 10 s** (`--attempt-timeout`). With the current type an attempt to a hung
  server ends only at that timeout, and the change follows it: compare types with the same value.
- **Selection changes come from Crown's log** (`--switch-re`, `--group`; the default reads the `auto-selector` lines
  of the group `proxy`). Give a new type's line format there. Traffic variants also count the server changes the
  connections themselves saw, which does not depend on the log.
- **Crown can stay off the ordinary servers** after a run (the current type sometimes keeps traffic on a whitelist
  server while the log says it went back). `measure.py` then reconnects it through `crown_ui.py` after 120 s and
  marks the next run (`--reconnect stuck|each|never`).
- **Windows' own traffic counts as probes**: with «Системный прокси» the VM's Store, Delivery Optimization and
  Windows Update go through Crown to the selected server, mostly in the first minutes after `vm-reset`, and their TLS
  first packets (550-650 bytes) are under the relay's 900. Crown's own checks of the stand have a 169-byte first
  packet: count them by `first` in `relay.log`; Crown's log names the process of every connection (`found process path`).
- **s10 restarts Crown** in its `start` parts (Disconnect, then `Crown.exe` and `ThroneCore.exe` of `C:\crown` stopped
  by PID and Crown started anew, as after a reboot), so it is not part of `all`. Parts with
  `--s10 b-start,b-reconnect,a-start,a-reconnect` (the default), run interleaved. Before each run the network is
  ordinary, Crown is reconnected until its check says `normal`, the selection is on an ordinary server and the selector
  checks for 30 s; the network then changes while Crown is disconnected (`b` waits for the firewall block of
  the first DNS round of `block-loop.ps1`). Nothing of Crown's is edited: a run counts as warm or cold by what the core got at Start
  (`crown autotune: ... warm N`). The time counts from the core's `crown auto: core started` line; the old type has no
  tier line, so with it the servers for whitelists go first with the whitelist rules (the copy of «Авто»).
- **s8 turns the adapter off**: `vm-run` keeps working (VMBus); the relay listens on all addresses, so the servers
  come back with the address.
- **s5 waits for the return to the ordinary tier** within `--settle`. The current type takes 79-413 s for it, so
  give s5 `--settle 600`, or most of its runs end in "did not come back".
- **s11 shows what a stall of the whole path does** (#219), which the stand otherwise meets only by chance (a 9 s
  stall of the check host in s7 of #206, s5 of #207). `--runs` counts per stall length: `--runs 5` takes about 25 minutes. Before
  #219 the healthy selected server lost its connections when its check sent into the stall missed and the backups
  checked after it answered.
- **Do not edit `run.sh` while it runs**: bash reads the script as it goes, and a rewrite breaks the run at its
  copy-back step. The data stays in `C:\testvm\measure-out\<stamp>` in the VM; copy it out with `vm-copy -FromGuest`.

### YouTube playback through «Авто»

With the same five-server stand and Crown connected in System proxy mode, use a regular Edge window in the
clean English VM. The player error near 45 seconds also occurred without Crown when Edge was launched with
`--remote-debugging-port=0`. The playback check uses the visible seek slider through Windows UI Automation.

```bash
"$KIT/testvm/vm-copy" "$KIT/stands/autoselect" 'C:\testvm\measure'
"$KIT/testvm/vm-ui" "$KIT/stands/autoselect/youtube.py" steady
"$KIT/testvm/vm-ui" "$KIT/stands/autoselect/youtube.py" hang
"$KIT/testvm/vm-ui" "$KIT/stands/autoselect/youtube.py" pause
"$KIT/testvm/vm-copy" -FromGuest 'C:\testvm\ui\out' "$CROWN_TMP/<issue>/playback"
```

Each run watches a public video and seeks to 4:30 after 85 seconds. Keep the 1280×800 desktop free during the run.
`steady` checks six minutes of ordinary playback. The two recovery tests each last two minutes.
`hang` keeps the selected server silent through the seek
and expects one switch. `pause` interrupts all five routes for five seconds and expects no switch or forced
closure. The JSON files contain the server codes, switch times relative to the interruption, and the playhead
in seconds at each sample. A startup failure (for example a consent screen) gives no failover measurement.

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
