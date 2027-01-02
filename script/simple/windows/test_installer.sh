#!/bin/bash
# Crown: static checks of the Simple test installer (FolkiDevv/CrownDesktop#309). Nothing is installed or run: the
# rules below read crown_simple_test.iss, and on Windows with Inno Setup the script is compiled from a synthetic build
# (files with the right first bytes, never real programs) and build_installer.sh's guards are exercised.
#
#   script/simple/windows/test_installer.sh      from the repository root; Git Bash, or any bash for the rules alone
#
# ISCC comes from $ISCC, then from PATH; without it, or off Windows, the compile cases are skipped and say so.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../../.." && pwd)"
ISS="$HERE/crown_simple_test.iss"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

passed=0
failed=0
skipped=0
ok() { passed=$((passed + 1)); }
bad() {
    failed=$((failed + 1))
    echo "FAIL: $*" >&2
}
check() {
    local want="$1" name="$2"
    shift 2
    if "$@" > "$TMP/log" 2>&1; then got=pass; else got=fail; fi
    if [ "$got" = "$want" ]; then
        ok
    else
        bad "$name: expected $want, got $got"
        sed 's/^/    /' "$TMP/log" >&2
    fi
}

#### Rules on the script ####
# The [Code] comments name what the installer never does; the rules read the script without its comment lines.
code="$(tr -d '\r' < "$ISS" | grep -v '^[[:space:]]*;' | sed 's|[[:space:]]//.*$||; /^[[:space:]]*\/\//d')"
has() { grep -qiE -- "$1" <<< "$code"; }

guid="$(sed -n 's/^#define AppGuid "\([0-9A-F-]*\)"$/\1/p' <<< "$code")"
if [[ "$guid" =~ ^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$ ]]; then ok; else bad "AppGuid is not a GUID: '$guid'"; fi
prod="$(tr -d '\r' < "$REPO/script/windows_installer.iss" | sed -n 's/^#define AppGuid "\([0-9A-F-]*\)"$/\1/p')"
[ -n "$prod" ] && [ "$guid" != "$prod" ] && ok || bad "AppGuid must differ from the production installer's ($prod)"
case "$guid" in 29950A94*) bad "AppGuid is Throne's" ;; *) ok ;; esac
has '^AppId=\{\{\{#AppGuid\}\}$' && ok || bad "AppId must be the test GUID"

for rule in '^PrivilegesRequired=lowest$' '^PrivilegesRequiredOverridesAllowed=$' '^CloseApplications=no$' \
    '^RestartApplications=no$' '^ChangesAssociations=no$' '^ChangesEnvironment=no$' \
    '^DefaultDirName=\{userpf\}\\' '^OutputBaseFilename=Crown-simple-test-setup-windows-x64$'; do
    has "$rule" && ok || bad "missing: $rule"
done
# Release asset names are a contract for the updater (docs/agents/release.md): never one of them, nor the Qt setup's.
has '^OutputBaseFilename=Crown-Setup' && bad "OutputBaseFilename looks like a release asset" || ok

# What the lab installer never registers or touches: production links and associations, autostart, tasks, services,
# firewall, network, elevation, machine-wide places, other users.
for forbidden in '^\[Registry\]' '^\[Tasks\]' '^\[INI\]' '^\[UninstallRun\]' 'HKLM|HKA[^a-z]|HKCR|HKEY_LOCAL_MACHINE|HKEY_CLASSES_ROOT' \
    'Software\\Classes' 'CurrentVersion\\Run' 'schtasks|ScheduledTask|sc\.exe|New-Service|netsh|NetFirewall|firewall' \
    'elevated-helper|runascurrentuser|runasoriginaluser|ExecAsOriginalUser|ShellExec\(.*runas' \
    '\{(autopf|commonpf|commonpf32|commonpf64|autoprograms|commonprograms|autodesktop|commondesktop|userdesktop|userstartup|commonstartup|autostartup|commonappdata|sys|win)\}' \
    'crown://|ChangesAssociations=yes|AppMutex' 'TerminateProcess|\.Terminate\(|taskkill|Stop-Process' \
    'RegWrite|RegDelete|DeleteFile\(|RemoveDir\(' '(^|[^a-z])tun([^a-z]|$)|wintun|wfp'; do
    if has "$forbidden"; then bad "forbidden in the installer: $forbidden ($(grep -inE -- "$forbidden" <<< "$code" | head -3 | tr '\n' ' '))"; else ok; fi
done
# The only folder it ever deletes is its own rollback copy in %TEMP%.
deltree="$(grep -iE 'DelTree\(' <<< "$code" | grep -vE 'DelTree\(BackupDir, True, True, True\)' || true)"
[ -z "$deltree" ] && ok || bad "DelTree of something other than the rollback copy: $deltree"
# Only the client reads the owner record. CheckTarget reserves the stand folder name.
other="$(sed -E "s/Leaf = 'crown-simple-stand'//g; s/--quit-owner//g" <<< "$code")"
if grep -qiE 'crown-simple-stand|owner|LoadStrings?FromLockedFile' <<< "$other"; then bad "installer accesses owner data"; else ok; fi
if has '(^|[^-])--?quit([^[:alnum:]_-]|$)'; then bad "untargeted quit"; else ok; fi

# Match facts in order within one routine, ignoring formatting and standalone log messages.
routine() {
    awk -v name="$1" '
        $1 == "function" || $1 == "procedure" { active = ($2 ~ ("^" name "[(;:]")) }
        active && NF && $1 !~ /^Log\(/ { $1 = $1; printf "%s ", $0 }
    ' <<< "$code"
}
ordered() {
    local body="$1" fact
    shift
    for fact in "$@"; do
        [[ "$body" == *"$fact"* ]] || { bad "missing or out of order: $fact"; return; }
        body=${body#*"$fact"}
    done
    ok
}

ordered "$(routine AppPrefix)" 'Result := Lowercase(AddBackslash(AppDir));'
ordered "$(routine IsOurs)" 'Result := Lowercase(ExtractFilePath(ExePath)) = AppPrefix;'
snapshot="$(routine FindOurProcesses)"
[ "$(grep -oiE 'Result := True' <<< "$snapshot")" = 'Result := True' ] && ok || bad "ambiguous WMI success"
ordered "$snapshot" 'Result := False;' 'ExecQuery(' 'ProcessId, Name, ExecutablePath FROM Win32_Process' \
    'if VarIsNull(Process.ExecutablePath) then RaiseException(' 'ExePath := Process.ExecutablePath;' \
    "if ExePath = '' then RaiseException(" 'if not IsOurs(ExePath) then Continue;' 'Name := Process.Name;' \
    'if CompareText(ExePath, AddBackslash(AppDir) + Name) <> 0 then RaiseException(' \
    'All[N] := Process.ProcessId;' 'if All[N] = 0 then RaiseException(' "if CompareText(Name, 'Crown.exe') = 0 then" \
    'Coordinators[N] := All[GetArrayLength(All) - 1];' 'Result := True; except'

stop="$(routine StopOurApp)"
[ "$(grep -oiw 'Exec' <<< "$stop")" = Exec ] && ok || bad "expected one Exec in StopOurApp"
[ "$(grep -oiE 'QuitSent[[:space:]]*:=' <<< "$code")" = 'QuitSent :=' ] && ok || bad "expected one QuitSent assignment"
scan='if not FindOurProcesses(All, Coordinators, Names) then Exit;'
ordered "$stop" 'Result := False;' "$scan" 'if GetArrayLength(Coordinators) <> 1 then begin Exit; end;' \
    "if not Exec(AddBackslash(AppDir) + 'Crown.exe', '--quit-owner ' + IntToStr(Coordinators[0])," \
    'AppDir, SW_HIDE, ewWaitUntilTerminated, Code) then begin Exit; end;' \
    'if Code <> 0 then begin Exit; end;' 'QuitSent := True;' 'WaitForExit(All, QuitWaitMs);' "$scan" 'Result := GetArrayLength(All) = 0;'

# Nothing outside the new files changes: Qt's installer and the workflows stay as they are.
for keep in script/windows_installer.iss script/build_windows_installer.sh; do
    [ -f "$REPO/$keep" ] && ok || bad "$keep is gone"
done

#### PowerShell parses ####
WINDOWS=0
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) WINDOWS=1 ;; esac
if [ "$WINDOWS" = 1 ] && command -v powershell.exe > /dev/null; then
    for ps in "$HERE/make_test_icon.ps1" "$HERE/vm_check.ps1"; do
        # Windows PowerShell 5.1 reads a .ps1 without a BOM as ANSI: the scripts stay ASCII.
        if LC_ALL=C grep -q '[^ -~[:space:]]' "$ps"; then bad "$(basename "$ps") is not ASCII"; else ok; fi
        # shellcheck disable=SC2016 # PowerShell variables
        check pass "$(basename "$ps") parses" powershell.exe -NoProfile -NonInteractive -Command \
            '$e = $null; [void][System.Management.Automation.Language.Parser]::ParseFile('"'$(cygpath -w "$ps")'"', [ref]$null, [ref]$e); if ($e) { $e | % { $_.ToString() }; exit 1 }'
    done
else
    skipped=$((skipped + 2))
fi

#### Compile from a synthetic build ####
ISCC="${ISCC:-$(command -v iscc.exe || command -v ISCC.exe || true)}"
if [ "$WINDOWS" = 1 ] && [ -n "$ISCC" ] && [ -f "$ISCC" ]; then
    # shellcheck source=script/simple/lib.sh
    . "$HERE/../lib.sh"
    simple_target windows-x64
    fake() {
        local dir="$1"
        rm -rf "$dir"
        mkdir -p "$dir/$BIN" "$dir/$RES/licenses"
        for name in Crown CrownUI ThroneCore; do
            printf 'MZ\220\0synthetic %s\n' "$name" > "$dir/$BIN/$name.exe"
        done
        printf 'MZ\220\0dll\n' > "$dir/$BIN/libcronet.dll"
        echo "GPL-3.0" > "$dir/$RES/LICENSE"
        echo "slint v1.19.1 GPL-3.0-only" > "$dir/$RES/licenses/rust-crates.txt"
        echo "Crown github.com/sagernet/sing-box v1.0.0" > "$dir/$RES/licenses/go-modules.txt"
        printf 'Crown simple test build\ntarget: windows-x64\ncommit: %s\n' "0123456789abcdef0123456789abcdef01234567" \
            > "$dir/$RES/crown-simple-test.txt"
    }
    pkg="$TMP/pkg"
    mkdir -p "$pkg"
    fake "$pkg/stage"
    BUILD="$HERE/build_installer.sh"

    check pass "build from a build_simple.sh output" bash "$BUILD" "$pkg" "$TMP/out1"
    [ -s "$TMP/out1/Crown-simple-test-setup-windows-x64.exe" ] && ok || bad "no setup in out1"
    grep -q 'Crown-simple-test-setup-windows-x64.exe' "$TMP/out1/SHA256SUMS" 2> /dev/null && ok || bad "no setup sum"
    [ "$(od -An -tx1 -N6 "$TMP/out1/crown-simple-test.ico" 2> /dev/null | tr -d ' \n')" = 000001000900 ] && ok \
        || bad "the icon is not an .ico of 9 images"
    check pass "build again into its own folder" bash "$BUILD" "$pkg" "$TMP/out1"
    check pass "build from the Crown folder" bash "$BUILD" "$pkg/stage/Crown" "$TMP/out2"

    mkdir -p "$TMP/foreign" && echo keep > "$TMP/foreign/keep.txt"
    check fail "refuses a folder it did not make" bash "$BUILD" "$pkg" "$TMP/foreign"
    [ -f "$TMP/foreign/keep.txt" ] && ok || bad "a foreign folder was emptied"
    check fail "refuses a folder that is no package" bash "$BUILD" "$TMP/foreign" "$TMP/out3"
    check fail "refuses an output inside the package" bash "$BUILD" "$pkg" "$pkg/stage/out"
    [ ! -e "$pkg/stage/out/Crown-simple-test-setup-windows-x64.exe" ] && ok || bad "built into the package"
    rm -rf "$pkg/stage/out"
    touch "$pkg/$SIMPLE_OUT_MARKER"
    check fail "refuses an output containing the package" bash "$BUILD" "$pkg/stage/Crown" "$pkg"
    [ -s "$pkg/stage/Crown/Crown.exe" ] && ok || bad "the input package was deleted"

    fake "$pkg/stage" && echo qt > "$pkg/stage/Crown/Qt6Core.dll"
    check fail "refuses a build with Qt" bash "$BUILD" "$pkg" "$TMP/out4"
    fake "$pkg/stage" && rm "$pkg/stage/Crown/CrownUI.exe"
    check fail "refuses a build without CrownUI" bash "$BUILD" "$pkg" "$TMP/out5"

    # The script's own compile-time guards, without build_installer.sh's checks in front.
    fake "$pkg/stage" && rm "$pkg/stage/Crown/ThroneCore.exe"
    check fail "ISPP refuses a stage without ThroneCore" env MSYS_NO_PATHCONV=1 "$ISCC" /Q \
        "/DStageDir=$(cygpath -w "$pkg/stage/Crown")" "/DIconFile=$(cygpath -w "$TMP/out1/crown-simple-test.ico")" \
        "/O$(cygpath -w "$TMP/out6")" "$(cygpath -w "$ISS")"
    fake "$pkg/stage" && mkdir "$pkg/stage/Crown/config"
    check fail "ISPP refuses a stage with user data" env MSYS_NO_PATHCONV=1 "$ISCC" /Q \
        "/DStageDir=$(cygpath -w "$pkg/stage/Crown")" "/DIconFile=$(cygpath -w "$TMP/out1/crown-simple-test.ico")" \
        "/O$(cygpath -w "$TMP/out7")" "$(cygpath -w "$ISS")"
    check fail "ISPP needs StageDir" env MSYS_NO_PATHCONV=1 "$ISCC" /Q "/O$(cygpath -w "$TMP/out8")" "$(cygpath -w "$ISS")"
else
    echo "skipped: compile cases (need Git Bash on Windows and Inno Setup's ISCC.exe)" >&2
    skipped=$((skipped + 14))
fi

echo "test_installer.sh: $passed passed, $failed failed, $skipped skipped"
[ "$failed" -eq 0 ]
