# Test VMs

The steps of a VM session and what to do when one goes wrong: the `vm-testing` skill (`.agents/skills/vm-testing/`).
This file is the reference behind it.

Two identical isolated Hyper-V VMs with Windows 11 Enterprise Evaluation, `CrownTestVM` and `CrownTestVM2`, run in
parallel. Every live check of the app runs here, UI included, never on the host (owner's order): the owner's VPN
runs on the host, and the app does not start there in any build.

The scripts are in `$KIT/testvm/`. Their state lives on the machine (`kit/machine.env`):

| What | Where |
|---|---|
| Ready marker | `$CROWN_TESTVM_STATE/READY`. Missing: the VMs are not ready, see "Rebuild" |
| Which VMs `vm-lock` hands out | `$CROWN_TESTVM_STATE/vms.txt`, one name per line |
| Locks | `$CROWN_TESTVM_STATE/lock` (`CrownTestVM`), `lock2` (`CrownTestVM2`); owner in `owner` |
| VM files | `$CROWN_TESTVM_DIR/<VM>/` (fast disk) |
| ISO, downloads, credentials | `$CROWN_TESTVM_SECRETS/` (user-only ACL). Never copy credentials anywhere |

Inside each VM: Generation 2, Secure Boot, vTPM, 4 vCPU, 2–6 GB dynamic memory. Network `Default Switch` (host NAT):
the VM has internet and sees the host, but changes nothing on it. User `crown`, local admin, auto-logon, **UAC off**.
Checkpoint `clean` (with memory: after a reset the VM is at the desktop). Python 3.13 with pywinauto and Pillow;
sing-box in `C:\testvm\tools\sing-box.exe`; VC++ runtime. Work folders: `C:\testvm\` (tools, excluded from Defender)
and `C:\crown\` for Crown (scanned by Defender, as on users' machines).

## Workflow

```bash
T="$KIT/testvm"
"$T/vm-lock" "<issue>"                 # takes a free VM, prints which (waits if both are busy)
trap '"$T/vm-unlock"' EXIT             # release it, on failure too
"$T/vm-reset"                          # back to "clean" and started
"$T/vm-copy" <wt>/build-crown/deployment/windows-amd64 'C:\crown'
"$T/vm-run-interactive" -Wait '(Start-Process C:\crown\Crown.exe -WorkingDirectory C:\crown -PassThru).Id'
"$T/vm-screenshot" "$CROWN_TMP/<issue>/shot.png"
"$T/vm-run" 'Get-Process Crown,ThroneCore | ft Id,Name,StartTime'
"$T/vm-copy" -FromGuest 'C:\crown\config\logs' "$CROWN_TMP/<issue>/vm-logs"
"$T/vm-unlock"
```

PowerShell: the same scripts with `.ps1`. Hold a lock for one series of checks only (about 30 minutes at most), and
release it as soon as the run ends. At the end of a series the VM may stay running, or stop it with `vm-reset -Stop`.

**Which VM.** `vm-lock` takes the first free VM and writes the agent's session key (`T3CODE_THREAD_ID`, otherwise
`CLAUDE_CODE_SESSION_ID`) into the lock. The other `vm-*` calls of the same agent find their VM by that key.
`CROWN_VM=<name>` or `-VM <name>` on any `vm-*` chooses explicitly; use it when the work runs in another thread or
subagent than the one that took the lock (pass it the VM name), or when one agent holds both VMs. `vm-*` refuse a VM
locked by someone else. A lock older than 30 minutes whose owner is clearly gone: report it, do not break it.

## Scripts

| Script | Does |
|---|---|
| `vm-status` | read-only: READY, which VMs `vm-lock` hands out, who holds each lock and how long, VM state in Hyper-V (`-NoHyperV`: files only). Needs no lock |
| `vm-lock <task>` / `vm-unlock` | take a free VM (prints which) / release yours. Every `vm-*` refuses to work without the lock |
| `vm-reset` | back to `clean`, start, wait for PowerShell Direct. `-Stop` turns the VM off |
| `vm-copy <src> <dst>` | host → VM; `-FromGuest` VM → host. The destination is replaced as a whole |
| `vm-run '<PowerShell>'` | runs in the VM through PowerShell Direct (session 0, VM admin); prints output, returns the exit code; `-TimeoutSec` |
| `vm-run-interactive '<PowerShell>'` | runs in the user's desktop session (desktop, HKCU, GUI, tray). `-Wait` waits and returns the code |
| `vm-screenshot <file.png>` | VM screen to the host, from outside through Hyper-V: works even when the GUI hangs |
| `vm-ui <script.py> [args]` | a pywinauto (`backend="uia"`) script in the user's session. Collect `C:\testvm\ui\out` with `vm-copy -FromGuest` |
| `host-netstate` | the HOST's network settings (proxy, adapters, routes, DNS): compare before and after, the host must not change |

- Processes started by `vm-run` die when the command ends (PowerShell Direct closes the session). Start Crown, test
  servers and anything long-lived with `vm-run-interactive`.
- From Git Bash, pass PowerShell text in single quotes.
- There are no shared folders: only `vm-copy`. Keep results on the host in `$CROWN_TMP/<issue>/`.
- **`vm-run-interactive` registers its task with RunLevel Highest**, so what it starts is elevated. For a
  non-elevated user process (Crown started by the user, Inno's `runasoriginaluser` restart), start it through a task
  with RunLevel Limited.
- **A child that inherits the output pipe makes `vm-run-interactive -Wait` hang** (seen with a stand starter). The
  process still comes up: check it with `vm-run`.

## Installer

```bash
"$T/vm-copy" "$CROWN_TMP/<issue>/setup/Crown-Setup-1.0.0-test-windows-x64.exe" 'C:\testvm\Crown-Setup.exe'
"$T/vm-run-interactive" -Wait -TimeoutSec 900 '$p = Start-Process C:\testvm\Crown-Setup.exe -ArgumentList "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /TASKS=autostart /LOG=C:\testvm\setup.log" -Wait -PassThru; $p.ExitCode'
"$T/vm-run" 'Get-Content C:\testvm\setup.log -Tail 30; Get-ScheduledTask | ? TaskName -like "*Crown*" | ft TaskName,State'
# uninstall
"$T/vm-run-interactive" -Wait -TimeoutSec 600 '$u = Get-ChildItem "C:\Program Files\Crown\unins*.exe" | Select -First 1; (Start-Process $u.FullName -ArgumentList "/VERYSILENT /SUPPRESSMSGBOXES /LOG=C:\testvm\uninstall.log" -Wait -PassThru).ExitCode'
```

Run the installer through `vm-run-interactive`: it needs the desktop user (HKCU, `runasoriginaluser`, shortcuts).
Silent installs and updates that must behave as on a user's machine need a split token first:
`vm-run 'Set-ItemProperty HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System EnableLUA 1; Set-ItemProperty HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System ConsentPromptBehaviorAdmin 0; Restart-Computer -Force'`
(elevation is then silent). `vm-reset` undoes it.

The VC++ runtime is installed in `clean` (pywinauto needs it), so the VM cannot catch a missing runtime dependency:
check dependencies on the host with `dumpbin /dependents Crown.exe` in the MSVC environment.

An installed Crown logs to `C:\Users\crown\AppData\Local\Crown\config\logs\throne.log`; a clean restart truncates it.

## Scenarios

`$T/examples/e2e.sh <deploy folder> <results folder>` is the reference end-to-end run: deploy, the test server,
import, system proxy, TUN, reset, host network compared before and after. Take it as a template.

**System proxy.** Turn it on in Crown, then:
```bash
"$T/vm-run-interactive" -Wait 'Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings" | fl ProxyEnable,ProxyServer'
"$T/vm-run-interactive" -Wait '(Invoke-WebRequest https://github.com -UseBasicParsing).StatusCode'
"$T/vm-run" 'Select-String C:\testvm\server\sing-box.log -Pattern "github.com" | Select -Last 3'
```
The proxy is an HKCU setting: read it in the interactive session, not with `vm-run`.

**TUN.**
```bash
"$T/vm-run" 'Get-NetAdapter | ft Name,InterfaceDescription,Status; Get-NetRoute -AddressFamily IPv4 | ? DestinationPrefix -in "0.0.0.0/0","0.0.0.0/1","128.0.0.0/1" | ft'
"$T/vm-run" 'curl.exe -s -o NUL -w "%{http_code} %{remote_ip}" --noproxy "*" https://github.com'
"$T/vm-run" 'Select-String C:\testvm\server\sing-box.log -Pattern "140\.82\." | Select -Last 3'
```
Without sniffing the server sees the IP, not the name: look for the address `%{remote_ip}` returned. TUN covers the
whole VM, so `vm-run` sees it too.

**Autostart.** Turn it on (in Crown, or `/TASKS=autostart`), restart the VM, and wait for Crown:
```bash
"$T/vm-run" 'Restart-Computer -Force'
for i in $(seq 40); do "$T/vm-run-interactive" -Wait 'if (-not (Get-Process Crown -ea 0)) { exit 1 }; Get-Process Crown | ft Id,StartTime' && break; done
```

**Elevation and UAC.** UAC is off in the VM: the `crown` user always has a full token. Use the split-token switch
from "Installer" to check the non-admin path; `vm-reset` undoes it.

## UIA

```python
from pywinauto import Application
from PIL import ImageGrab
app = Application(backend="uia").connect(path="Crown.exe", timeout=60)
w = app.window(auto_id="QApplication.CrownSimpleWindow")   # classic window: auto_id="QApplication.MainWindow"
w.wait("visible", timeout=30)
w.print_control_identifiers(depth=4)
ImageGrab.grab().save(r"C:\testvm\ui\out\shot.png")
```

Ready actions in the classic interface (open it from the simple window, import a link, start a profile, the System
proxy and Tun mode boxes, state): `examples/crown_classic.py`. A dump of the element tree: `examples/ui_dump.py`. The
classic interface opens from the simple window: Settings › Advanced mode › Classic interface › Open anyway.

## Hyper-V rights

The host user is in "Hyper-V Administrators", but a logon session older than that membership has a token without
the group. Then the scripts hand Hyper-V code to the queue `$CROWN_TESTVM_STATE/queue`, which the scheduled task
`CrownTestVM-HV` runs (S4U, the same user, a fresh token, no stored password). Its worker
(`C:\ProgramData\CrownTestVM`, writable only by admins) starts jobs through `drop-admin.exe`: Administrators become
deny-only, privileges are dropped, Hyper-V Administrators stays. Worker log: `C:\ProgramData\CrownTestVM\logs\worker.log`.

The worker path takes 6–9 s per call, so its job only launches the body (`lib/run-detached.ps1`) and the resident
dispatcher `lib/hv-daemon.ps1`, then exits. While the dispatcher lives (`$CROWN_TESTVM_DIR/hvd/heartbeat` fresh; it
exits after 30 idle minutes), `vm-*` hand jobs to it in about 0.5 s. Its log: `$CROWN_TESTVM_DIR/hvd/daemon.log`.

Once the user logs on again, the group is in the normal token and `lib/common.ps1` runs Hyper-V code directly; the
task can then be removed ("Cleanup").

Install or repair the task (one UAC prompt): `powershell.exe -File "$T/setup/request-hv-task.ps1"`. It writes the
queue path from `machine.env` into the installed worker and compiles `drop-admin.exe` from `setup/drop-admin.cs`.

## Rebuild

From scratch (the first VM):
```bash
"$T/vm-lock" setup -VM CrownTestVM
powershell.exe -File "$(cygpath -w "$T/setup/create-vm.ps1")"      # unattended Windows install, 20-40 min
powershell.exe -File "$(cygpath -w "$T/setup/provision-vm.ps1")"   # tools + checkpoint clean
"$T/vm-unlock" -VM CrownTestVM
```
The second VM is a clone of the first one's `clean` (the first stays untouched):
```bash
"$T/vm-lock" setup -VM CrownTestVM2
powershell.exe -File "$(cygpath -w "$T/setup/clone-vm.ps1")" -Name CrownTestVM2 -ComputerName CROWNTEST2
"$T/vm-unlock" -VM CrownTestVM2       # and add the name to vms.txt
```
Move a VM's files: `setup/move-vm.ps1 -Name <VM> -Destination <folder>` (checkpoints are kept).

ISO: `$CROWN_TESTVM_SECRETS/iso/Win11_26H2_Enterprise_Eval_en-us.iso` (Microsoft Evaluation Center, en-US; SHA-256
in `iso/sha256.txt`). Downloads for provisioning: `$CROWN_TESTVM_SECRETS/dl`. The answer file template is
`setup/autounattend.template.xml`: the password goes only into the install ISO, which is deleted afterwards. Remove
the old VM before `create-vm.ps1`. Write `READY` when both VMs are provisioned.

## Cleanup at the end of the project

Only when the owner says the project is over. The VM files take about 50 GB on the system disk. First make sure no
lock is held, and empty `vms.txt` so nobody takes a VM again.

```bash
cat > "$CROWN_TMP/tvm-remove.ps1" <<PS
. '$(cygpath -w "$T/lib/common.ps1")'
Invoke-TvmHyperV -Code @'
foreach (\$n in 'CrownTestVM', 'CrownTestVM2') {
    \$vm = Get-VM \$n -ErrorAction SilentlyContinue
    if (-not \$vm) { continue }
    if (\$vm.State -ne 'Off') { Stop-VM \$vm -TurnOff -Force }
    \$path = \$vm.Path
    Remove-VM \$vm -Force
    Remove-Item -Recurse -Force \$path -ErrorAction SilentlyContinue
    "removed \$n (\$path)"
}
'@
PS
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(cygpath -w "$CROWN_TMP/tvm-remove.ps1")"
pid=$(cat "$CROWN_TESTVM_DIR/hvd/heartbeat" 2>/dev/null) && powershell.exe -NoProfile -Command "Stop-Process -Id $pid -Force"
rm -rf "$CROWN_TESTVM_DIR" "$CROWN_TMP/tvm-remove.ps1" "$CROWN_TESTVM_STATE/READY"
```

Then, as admin (UAC): `Unregister-ScheduledTask CrownTestVM-HV -Confirm:$false; Remove-Item -Recurse -Force
C:\ProgramData\CrownTestVM`. `$CROWN_TESTVM_SECRETS` (ISO, downloads, credentials) stays until the owner decides.

## Limits

- **Evaluation lasts 90 days** from install; the clone shares the date
  (`vm-run 'cscript //nologo C:\Windows\System32\slmgr.vbs /dlv'`). Extend with `slmgr.vbs /rearm`, a restart and a
  new `clean`, or rebuild.
- Each running VM takes up to 6 GB RAM and 4 cores; each VM's files about 25–30 GB.
- One interactive session per VM. `vm-screenshot` shows the console.
- Windows Update is off in the VMs, for reproducibility.
