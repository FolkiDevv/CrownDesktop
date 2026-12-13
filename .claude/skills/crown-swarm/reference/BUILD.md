# Local build

The toolchain lives outside the repository, in `$CROWN_TOOLCHAINS` (`kit/machine.env`). It repeats CI's Windows x64
build. Admin rights are not needed.

| What | Where in `$CROWN_TOOLCHAINS` |
|---|---|
| Go 1.27.5, GOPATH, module cache | `go/`, `gopath/` (GOCACHE is on the fast disk, set by `env.sh`) |
| Linux Go 1.27.5, for WSL | `go-linux/` |
| protoc 36.2, protoc-gen-go, protoc-gen-go-grpc | `protoc-36.2/bin`, `gopath/bin` |
| Qt 6.12.1 x64, static (throneproj/buildqt) | `qt-6.12.1-x64/` |
| OpenSSL x64 | `openssl-x64/` |
| sccache (shared cache, 10 GB) | `sccache/`, `sccache-cache/` |
| Inno Setup (per-user) | `innosetup/` (`ISCC.exe`) |
| MSVC 14.44, CMake, Ninja | VS 2022 Build Tools, on C: |

`. "$CROWN_TOOLCHAINS/env.sh"` (bash) or `. "$CROWN_TOOLCHAINS\env.ps1"` (PowerShell) puts them on PATH and sets
`CMAKE_PREFIX_PATH`, `OPENSSL_ROOT_DIR`, `ISCC`, `SCCACHE_DIR`. The MSVC environment is a separate call:
`crown_msvc_env` (bash) or `Enable-CrownMsvc` (PowerShell). Reinstall or change nothing in the toolchain: if
something is missing, say so in your report.

## build-crown.sh

```
bash "$KIT/build-crown.sh" <worktree> [core|gui|deploy|all|run|clean]...     # default: all
```

| Step | Does | Result |
|---|---|---|
| `core` | `GOOS=windows GOARCH=amd64 script/build_go.sh` | `<wt>/build-crown/core/deployment/windows-amd64/` |
| `gui` | `srslist.h`, CMake + Ninja with `cl` and sccache (configures once) | `<wt>/build/Crown.exe` and `.pdb` |
| `deploy` | packs the core and runs the real `script/deploy_windows.sh` | `<wt>/build-crown/deployment/windows-amd64/` |
| `run` | starts the deployed `Crown.exe` detached, prints its PID | |
| `clean` | removes the `build` and `build-crown` links | |

`<wt>/build` and `<wt>/build-crown` are junctions into `$CROWN_BUILD_ROOT/<worktree name>/` on the fast disk. Only
the script writes there (`COMMON.md`, rule 8). Logs: `<wt>/build-crown/logs/{core,gui,deploy}.log`; on failure the
script prints the last 40 lines.

Variables: `CROWN_JOBS` (default 6; keep it at most 6, four or five agents build at once), `CROWN_BUILD_TYPE`
(default `RelWithDebInfo`), `CROWN_NO_SCCACHE=1`, `CROWN_DASHBOARD=1` (embeds the sing-box dashboard, untracked
files in `res/dashboard`). C++ checks: configure the same tree with `-DCROWN_TESTS=ON`, then `ctest --test-dir build`.

Times on this machine: core about 2 min cold, seconds warm; GUI 3.5 min with a cold sccache, about 70 s warm; deploy
5 s. Each worktree takes about 1.2 GB.

## Traps

- **`CC=clang` is set in the user's environment.** Without explicit `cl`, CMake builds with clang's GNU driver and
  fails on `-Werror`. The script passes `cl` and reconfigures a tree configured with clang.
- **MSVC 14.44, not newer**: the Qt build is made with that toolset. The env functions pass `-vcvars_ver=14.44`.
- **No INCLUDE/LIB without vcvars**: `cl.exe` is on PATH but finds no headers. The env function also puts MSVC
  first in PATH, ahead of Git Bash's `link.exe`.
- **The version is empty** in a local build (`1.0.0.0`). Pass `INPUT_VERSION=x.y.z` (environment) or
  `-DINPUT_VERSION=...` (configure) when the version matters, for example for the updater.
- **Network at build time**: `srslist.h` (routeprofiles) and Go modules.
- **sccache leaves a shared background server.** Leave it running. Stats: `sccache --show-stats`.
- **A deployed build keeps its config next to the exe** (`config/`: `throne.db`, `crown.json`, `logs/`), so each
  worktree has its own profile. If the deploy folder is not writable, the app falls back to the real AppData profile.
- **The close button hides the window to the tray.** Stop the app by its PID, and its child `ThroneCore.exe`.
- **Copying over an exe that just exited can fail ("busy").** Compare hashes before you trust a run.
- **Linux-only code and `-race`**: WSL with `$CROWN_TOOLCHAINS/go-linux` (`/mnt/d/...` inside WSL); keep GOCACHE and
  GOMODCACHE for WSL under `$CROWN_TMP/<issue>`.

## Installer

```
. "$CROWN_TOOLCHAINS/env.sh"
<wt>/script/build_windows_installer.sh 1.0.0-test <wt>/build-crown/deployment/windows-amd64 "$CROWN_TMP/<issue>/setup"
```

Test it only in a VM (`TEST-VM.md`, "Installer").
