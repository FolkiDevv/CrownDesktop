---
name: vm-testing
description: Use before any live run of CrownDesktop (Crown.exe, ThroneCore, the installer, UI checks), and to manage the Hyper-V test VMs: status, taking or releasing one, a busy or stale lock, a hung VM, rebuild or cleanup.
---

# VM testing

Crown runs only inside a test VM, UI checks included: the owner's VPN runs on the host, so the host never starts
`Crown.exe` or `ThroneCore.exe`, portable builds included, and nobody clicks or captures the host desktop. Two
Hyper-V VMs, `CrownTestVM` and `CrownTestVM2`, are shared by every agent on this machine. A VM is a **lease**: take
it, use it for one series of checks, give it back.

```bash
T="$(git rev-parse --show-toplevel)/.agents/skills/crown-swarm/kit/testvm"   # Git Bash; PowerShell: the same names + .ps1
```

Every script, the installer, the scenarios (system proxy, TUN, autostart, UAC), UIA and the internals:
`.agents/skills/crown-swarm/reference/TEST-VM.md`. Test servers and stands: `STANDS.md` beside it. Machine paths
come from `~/.crown-swarm/machine.env` (template: `kit/machine.env.example`).

## A session

1. **Look.** `"$T/vm-status"`: READY, who holds each VM and for how long, the VMs' state in Hyper-V. `READY: НЕТ`
   means no live check now: list the scenarios as not verified and tell the owner; a rebuild is the owner's call.
   Both VMs busy: `vm-lock` waits up to 60 minutes (`-WaitMin`); do the work that needs no VM meanwhile.
2. **Take.** `"$T/vm-lock" "<issue or task>"`, and in the same script `trap '"$T/vm-unlock"' EXIT`. It prints the
   VM it gave you. The lock records your session key (`T3CODE_THREAD_ID`, else `CLAUDE_CODE_SESSION_ID`, or set
   `CROWN_VM_SESSION` yourself), and later `vm-*` calls with the same key find your VM. A process without that key
   (another shell, a subagent, another provider's agent) names the VM on every call: `-VM <name>` or
   `CROWN_VM=<name>`. Hand that name to whoever runs the checks for you.
3. **Reset.** `"$T/vm-reset"` returns the VM to checkpoint `clean`, at the desktop. Every lease starts here.
4. **Deploy and run.** `vm-copy` the build in: a portable build to `C:\crown`, installers and helpers to
   `C:\testvm\`. Start Crown, test servers and anything long-lived with `vm-run-interactive` (the desktop session);
   use `vm-run` for queries, since what it starts dies when it returns.
5. **Collect.** Evidence goes to `$CROWN_TMP/<task>/` on the host: `vm-screenshot`, `vm-copy -FromGuest` for logs.
   Copy logs out before restarting Crown or the VM: a clean restart truncates them. Cut subscription URLs, server
   addresses, UUIDs and keys out of what you save.
6. **Give back.** `"$T/vm-unlock"` the moment the series ends, on failure too. One lease is one series, about 30
   minutes; a longer measurement says its length in the lock name. When no more checks are planned, stop the VM
   first with `vm-reset -Stop`: a running VM holds up to 6 GB of host RAM.
7. **Check the host.** For anything that touches the network (proxy, TUN, routes, DNS), run `host-netstate` before
   and after the series: the host must come out unchanged.

The session is done when `vm-status` shows the VM free (or held by someone else) and the evidence sits on the host.

## Trouble

| Seen | Do |
|---|---|
| `vm-*` says the VM is not locked, or locked by another agent | your session key is gone (new shell, subagent): pass `-VM <name>` of the VM you hold. Another agent's VM stays theirs |
| a lock older than 30 minutes | `vm-status` shows its owner. Report it to the coordinator or the owner and leave it in place |
| `vm-run` or `vm-run-interactive -Wait` hangs | `vm-screenshot` and save it as evidence. A child that inherited the output pipe hangs `-Wait` while the process runs fine: check with `vm-run`. Otherwise `vm-reset` and repeat from step 3 |
| Hyper-V calls slow (6–9 s) or refused | the logon token lacks Hyper-V Administrators: calls go through the task `CrownTestVM-HV`. Repair: "Hyper-V rights" in `TEST-VM.md` (one UAC prompt, the owner's) |
| no checkpoint `clean`, a VM missing in Hyper-V, evaluation expired | report to the owner; "Rebuild" and "Limits" in `TEST-VM.md` |

VM files, checkpoints, `vms.txt`, `READY`, the scheduled task and `$CROWN_TESTVM_SECRETS` change only on the
owner's request. Files move between host and VM only through `vm-copy`.
