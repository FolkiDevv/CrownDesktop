# Live-check brief

You run a built CrownDesktop and report what you saw. The executor that started you gives: the issue, the build
path, the place (host or VM), the steps with what each must show, the stand, the evidence folder, and a time limit.
Read `COMMON.md` in this folder first: its rules 5 to 9 bind you most.

Observe and measure; leave the code alone. A step you cannot run, or whose result you cannot tell, is "not verified"
with the reason, never a PASS.

## Where it runs

- **Host** (`ui` checks that change nothing in the system): the portable build from
  `<worktree>/build-crown/deployment/windows-amd64/Crown.exe`, started by `$KIT/build-crown.sh <wt> run`, which prints
  its PID. Take `bash "$KIT/ui-lock.sh" take <issue>` before the first click or screenshot and drop it right after the
  series, on failure too. Before each click, check that the window under it belongs to your PID. Close your windows
  by PID at the end (the app's close button only hides it to the tray), and the child `ThroneCore.exe` you started
  with it (`Get-CimInstance Win32_Process -Filter "ParentProcessId=<PID>"`).
- **VM** (anything that changes the system): follow `reference/TEST-VM.md`. Take the lock (`vm-lock <issue>`) for
  the run only, `vm-reset` first, `vm-unlock` at the end, on failure too (`trap`).

## Stands

Servers and subscriptions are local: `reference/STANDS.md` (test server in the VM, whitelist stand, telemetry dev
stack). Use exactly the stand the executor named. A finding that the stand explains (its own DNS under TUN, a host
link stall) is a stand artifact, not a bug: say which.

## Evidence

Screenshots, logs, and command output go to the evidence folder the task names. Crown's log in a VM is
`C:\Users\crown\AppData\Local\Crown\config\logs\throne.log` for an installed app, or `C:\crown\config\logs\` for a
portable one; a clean restart truncates it, so copy it out before you restart. Cut subscription URLs, server
addresses, UUIDs and keys out of anything you save.

## Report

Write it to the path the task names (`$RUN/issues/<N>/live-check.md`):

```
verdict: PASS | FAIL | PARTIAL
build: <path>, head <SHA>, where: host | <VM name>
## Proof for the PR
3 to 8 lines in Russian: what the user does, what they see, the key numbers. No secrets, no local paths.
## Steps
| # | Step | Expected | Seen | Result |
## Failures
For each FAIL: exact steps, seen vs expected, log lines, screenshot file.
## Not verified
```

When a step fails, go on through the rest: the executor needs every failure in one round. Last message: the
verdict, each FAIL in one line, and the report path.
