; Crown for Windows x64. Built by script/build_windows_installer.sh; run silently for an update:
;   Crown-Setup-<version>-windows-x64.exe /VERYSILENT /SUPPRESSMSGBOXES
; A Crown started from this install is closed first and started again afterwards; the data in %LOCALAPPDATA%\Crown stays.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef AppVersionMajor
  #define AppVersionMajor "0"
#endif
#ifndef AppVersionMinor
  #define AppVersionMinor "0"
#endif
#ifndef AppVersionPatch
  #define AppVersionPatch "0"
#endif
#ifndef AppVersionBuild
  #define AppVersionBuild "0"
#endif
; The deployed windows-amd64 folder, relative to the repository root.
#ifndef DeployDir
  #define DeployDir "deployment\windows-amd64"
#endif

; Never Throne's {29950A94-...}: with the same AppId this installer would upgrade, and its uninstaller remove, Throne.
#define AppGuid "53CF6AA5-31B2-465E-ACCC-D31BE0869313"

[Setup]
AppId={{{#AppGuid}}
AppName=Crown
AppVersion={#AppVersion}
AppVerName=Crown {#AppVersion}
AppPublisher=Crown
AppPublisherURL=https://github.com/FolkiDevv/CrownDesktop
AppSupportURL=https://github.com/FolkiDevv/CrownDesktop/issues
VersionInfoVersion={#AppVersionMajor}.{#AppVersionMinor}.{#AppVersionPatch}.{#AppVersionBuild}
VersionInfoProductName=Crown
VersionInfoDescription=Crown Setup
VersionInfoCopyright=Crown
SourceDir=..
OutputDir=deployment
OutputBaseFilename=Crown-Setup-{#AppVersion}-windows-x64
SetupIconFile=res\crown\Crown.ico
UninstallDisplayName=Crown
UninstallDisplayIcon={app}\Crown.exe
WizardStyle=modern
; Program Files only (PrepareToInstall refuses any other /DIR): the core elevation grant trusts Crown.exe and ThroneCore.exe
; because only administrators can replace them there.
PrivilegesRequired=admin
DefaultDirName={autopf}\Crown
DisableDirPage=yes
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
; PrepareToInstall closes Crown itself; Restart Manager only catches what is left. It would restart Crown elevated, so the [Run]
; section starts it instead.
CloseApplications=force
RestartApplications=no
; Uninstall removes the associations Crown registers at runtime, so Explorer has to reload them.
ChangesAssociations=yes
; The crown:// link, autostart and the associations belong to the installing user, as the core elevation grant does.
UsedUserAreasWarning=no
ShowLanguageDialog=no
Compression=lzma2/ultra64
SolidCompression=yes
LZMAUseSeparateProcess=yes
LZMANumBlockThreads=4
; The default block is 4x the dictionary (256 MB), which would leave two of the four threads idle.
LZMABlockSize=118784

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ru"; MessagesFile: "compiler:Languages\Russian.isl"

[CustomMessages]
en.NotProgramFiles=Crown can only be installed into a folder inside %1.
ru.NotProgramFiles=Crown можно установить только в папку внутри %1.
en.AutoStart=Start Crown when I sign in to Windows
ru.AutoStart=Запускать Crown при входе в Windows
en.GrantStatus=Allowing Crown to connect in TUN mode without asking for administrator rights...
ru.GrantStatus=Разрешаем Crown подключаться в режиме TUN без запроса прав администратора...
en.DeleteUserData=Also delete your Crown servers, subscriptions, settings and logs?%n%nChoose No if you plan to install Crown again and want to keep them.
ru.DeleteUserData=Удалить также серверы, подписки, настройки и журналы Crown?%n%nВыберите «Нет», если собираетесь установить Crown снова и хотите их сохранить.
en.DataLeft=Setup could not delete your Crown data. Delete this folder yourself if you no longer need it:%n%n%1
ru.DataLeft=Не удалось удалить данные Crown. Если они больше не нужны, удалите эту папку сами:%n%n%1

[Tasks]
; Offered on the first install only: afterwards Crown's own settings decide, and an update must not bring back what was turned off.
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Check: not IsUpgrade
Name: "autostart"; Description: "{cm:AutoStart}"; Check: not IsUpgrade

[Files]
Source: "{#DeployDir}\*"; DestDir: "{app}"; Excludes: "*.pdb"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Crown"; Filename: "{app}\Crown.exe"
Name: "{autodesktop}\Crown"; Filename: "{app}\Crown.exe"; Tasks: desktopicon

[Registry]
; Crown registers crown:// and the profile associations itself on its first start when it finds this install path.
Root: HKA; Subkey: "Software\Crown"; ValueType: string; ValueName: "InstallPath"; ValueData: "{app}"; Flags: uninsdeletekey
; The same values Crown writes, so crown:// links work before its first start. Removed on uninstall by RemoveAssociations.
Root: HKCU; Subkey: "Software\Classes\crown"; ValueType: string; ValueName: ""; ValueData: "URL:Crown Protocol"; Check: not IsUpgrade
Root: HKCU; Subkey: "Software\Classes\crown"; ValueType: string; ValueName: "URL Protocol"; ValueData: ""; Check: not IsUpgrade
Root: HKCU; Subkey: "Software\Classes\crown\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\Crown.exe"" ""%1"""; Check: not IsUpgrade
; Crown moves this value into its own logon task on its first start (AutoRun_MigrateIfNeeded).
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "Crown"; ValueData: """{app}\Crown.exe"" -tray"; Tasks: autostart

[UninstallDelete]
Type: files; Name: "{app}\updater.old"

[Run]
; Every install, updates included: a changed ThroneCore.exe leaves the earlier grant stale, and Crown would ask for UAC again.
Filename: "{app}\Crown.exe"; Parameters: "--elevated-helper grant {code:GrantUserSid}"; StatusMsg: "{cm:GrantStatus}"; Flags: runhidden waituntilterminated; Check: CanGrantCore
; A silent update starts again the Crown it closed, in the tray as it was.
Filename: "{app}\Crown.exe"; Parameters: "-tray"; Flags: nowait runasoriginaluser; Check: RestartAfterSilentUpdate
Filename: "{app}\Crown.exe"; Description: "{cm:LaunchProgram,Crown}"; Flags: postinstall nowait skipifsilent; Check: CanStartAsUser

[UninstallRun]
; Removes every user's elevated-core task and protected ThroneCore copy for this install, and this user's autostart task.
Filename: "{app}\Crown.exe"; Parameters: "--elevated-helper uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "RevokeCoreElevation"

[Code]
const
  WM_QUERYENDSESSION = $0011;
  WM_ENDSESSION = $0016;
  ENDSESSION_CLOSEAPP = 1;
  SMTO_ABORTIFHUNG = 2;
  SYNCHRONIZE = $00100000;
  WAIT_TIMEOUT = $102;
  // Crown's own teardown (stopping the core, the system proxy and the kill switch) runs inside WM_ENDSESSION.
  EndSessionTimeoutMs = 30000;
  ExitWaitMs = 10000;

type
  TPidList = array of DWORD;

var
  CrownWasRunning: Boolean;
  OriginalUserRead: Boolean;
  OriginalUserElevated: Boolean;
  InstallFinished: Boolean;
  UserSid: String;
  SessionTargets: TPidList;

function EnumWindows(Callback: LongWord; Param: LongInt): BOOL;
  external 'EnumWindows@user32.dll stdcall';
function GetWindowThreadProcessId(Wnd: HWND; var ProcessId: DWORD): DWORD;
  external 'GetWindowThreadProcessId@user32.dll stdcall';
function SendMessageTimeout(Wnd: HWND; Msg: UINT; WParam, LParam: LongInt; Flags, Timeout: UINT; var MsgResult: DWORD): LongInt;
  external 'SendMessageTimeoutW@user32.dll stdcall';
function OpenProcess(Access: DWORD; Inherit: BOOL; ProcessId: DWORD): THandle;
  external 'OpenProcess@kernel32.dll stdcall';
function WaitForSingleObject(Handle: THandle; Milliseconds: DWORD): DWORD;
  external 'WaitForSingleObject@kernel32.dll stdcall';
function CloseHandle(Handle: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';

function IsUpgrade: Boolean;
begin
  Result := RegValueExists(HKA, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{' + '{#AppGuid}' + '}_is1', 'UninstallString');
end;

function AppPrefix: String;
begin
  Result := Lowercase(AddBackslash(ExpandConstant('{app}')));
end;

// Processes started from this install's folder; ThroneCore.exe alone is not enough, Throne ships one too.
function FindCrownProcesses(var Pids: TPidList): Boolean;
var
  Locator, Service, Processes, Process: Variant;
  ExePath: String;
  I, N: Integer;
begin
  SetArrayLength(Pids, 0);
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Service := Locator.ConnectServer('.', 'root\CIMV2');
    Processes := Service.ExecQuery('SELECT ProcessId, ExecutablePath FROM Win32_Process WHERE Name = ''Crown.exe'' OR Name = ''ThroneCore.exe''');
    for I := 0 to Processes.Count - 1 do
    begin
      Process := Processes.ItemIndex(I);
      if not VarIsNull(Process.ExecutablePath) then
      begin
        // Pascal Script converts a Variant to String on assignment, but not when passed as a String parameter.
        ExePath := Process.ExecutablePath;
        if Pos(AppPrefix, Lowercase(ExePath)) = 1 then
        begin
          N := GetArrayLength(Pids);
          SetArrayLength(Pids, N + 1);
          Pids[N] := Process.ProcessId;
        end;
      end;
    end;
  except
    Log('Could not list Crown processes: ' + GetExceptionMessage);
  end;
  Result := GetArrayLength(Pids) > 0;
end;

function IsSessionTarget(Pid: DWORD): Boolean;
var
  I: Integer;
begin
  Result := False;
  for I := 0 to GetArrayLength(SessionTargets) - 1 do
    if SessionTargets[I] = Pid then
    begin
      Result := True;
      Exit;
    end;
end;

// What Windows sends at sign-out: Crown handles it with the same teardown as its own Exit, which also saves the session.
function EndSessionWindow(Wnd: HWND; Param: LongInt): BOOL;
var
  Pid, Answer: DWORD;
begin
  GetWindowThreadProcessId(Wnd, Pid);
  if IsSessionTarget(Pid) then
  begin
    SendMessageTimeout(Wnd, WM_QUERYENDSESSION, 0, ENDSESSION_CLOSEAPP, SMTO_ABORTIFHUNG, 5000, Answer);
    SendMessageTimeout(Wnd, WM_ENDSESSION, 1, ENDSESSION_CLOSEAPP, SMTO_ABORTIFHUNG, EndSessionTimeoutMs, Answer);
  end;
  Result := True;
end;

procedure WaitForExit(const Pids: TPidList; TimeoutMs: Integer);
var
  Handle: THandle;
  Deadline, Left: Integer;
  I: Integer;
begin
  Deadline := TimeoutMs;
  for I := 0 to GetArrayLength(Pids) - 1 do
  begin
    Handle := OpenProcess(SYNCHRONIZE, False, Pids[I]);
    if Handle <> 0 then
    begin
      Left := Deadline;
      if Left < 0 then
        Left := 0;
      if WaitForSingleObject(Handle, Left) = WAIT_TIMEOUT then
        Deadline := 0;
      CloseHandle(Handle);
    end;
  end;
end;

procedure TerminateLeftovers;
var
  Locator, Service, Processes, Process: Variant;
  ExePath: String;
  I: Integer;
begin
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Service := Locator.ConnectServer('.', 'root\CIMV2');
    Processes := Service.ExecQuery('SELECT * FROM Win32_Process WHERE Name = ''Crown.exe'' OR Name = ''ThroneCore.exe''');
    for I := 0 to Processes.Count - 1 do
    begin
      Process := Processes.ItemIndex(I);
      if not VarIsNull(Process.ExecutablePath) then
      begin
        ExePath := Process.ExecutablePath;
        if Pos(AppPrefix, Lowercase(ExePath)) = 1 then
        begin
          Log('Terminating ' + ExePath);
          Process.Terminate(0);
        end;
      end;
    end;
  except
    Log('Could not stop Crown: ' + GetExceptionMessage);
  end;
end;

// True when a Crown of this install was running.
function CloseCrown: Boolean;
var
  Pids: TPidList;
begin
  Result := FindCrownProcesses(Pids);
  if not Result then
    Exit;
  Log('Closing Crown');
  SessionTargets := Pids;
  EnumWindows(CreateCallback(@EndSessionWindow), 0);
  WaitForExit(Pids, ExitWaitMs);
  TerminateLeftovers;
  Sleep(500);
end;

// A full path with no relative parts and none of the characters cmd.exe or a command line give a meaning to.
function IsPlainPath(const Path: String): Boolean;
var
  I: Integer;
begin
  Result := (Path <> '') and (CompareText(ExpandFileName(Path), Path) = 0) and (Pos('\..', Path) = 0) and (Pos('\.\', Path) = 0);
  if Result then
    for I := 1 to Length(Path) do
      if Pos(Path[I], '"%&^|<>!') > 0 then
      begin
        Result := False;
        Exit;
      end;
end;

// Only administrators can write below Program Files, which the core elevation grant relies on.
function InProgramFiles: Boolean;
var
  Root, App: String;
begin
  Root := Lowercase(AddBackslash(ExpandConstant('{commonpf64}')));
  App := ExpandConstant('{app}');
  Result := IsPlainPath(App);
  App := Lowercase(AddBackslash(App));
  Result := Result and (Pos(Root, App) = 1) and (Length(App) > Length(Root));
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if not InProgramFiles then
  begin
    Result := FmtMessage(CustomMessage('NotProgramFiles'), [ExpandConstant('{commonpf64}')]);
    Exit;
  end;
  CrownWasRunning := CloseCrown;
end;

function IsSid(const S: String): Boolean;
var
  I: Integer;
begin
  Result := (Length(S) > 4) and (Copy(S, 1, 4) = 'S-1-') and (S[Length(S)] <> '-');
  if Result then
    for I := 5 to Length(S) do
      if ((S[I] < '0') or (S[I] > '9')) and (S[I] <> '-') then
      begin
        Result := False;
        Exit;
      end;
end;

// The user who started Setup: the elevated core's scheduled task must run as that user, and the grant helper refuses any other.
// The file goes to the elevated account's %TEMP%, not to {tmp}, which only administrators can write: when another administrator
// elevated Setup over the shoulder, the original user cannot write there, and no grant is made for the wrong account.
procedure ReadOriginalUser;
var
  OutFile, Line, Whoami: String;
  Lines: TArrayOfString;
  Code, P, I: Integer;
  Read: Boolean;
begin
  if OriginalUserRead then
    Exit;
  OriginalUserRead := True;
  OutFile := AddBackslash(GetTempDir) + 'crown-setup-user-' + GetDateTimeString('yyyymmddhhnnsszzz', #0, #0) + '.csv';
  Whoami := '"' + ExpandConstant('{sys}\whoami.exe') + '"';
  Read := ExecAsOriginalUser(ExpandConstant('{cmd}'),
                             '/c (' + Whoami + ' /user /fo csv /nh & ' + Whoami + ' /groups /fo csv /nh) > "' + OutFile + '"',
                             '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) and LoadStringsFromFile(OutFile, Lines);
  DeleteFile(OutFile);
  if Read and (GetArrayLength(Lines) > 0) then
  begin
    // "computer\user","S-1-5-21-..."
    Line := Trim(Lines[0]);
    P := Pos(',"S-1-', Line);
    if P > 0 then
    begin
      Line := Copy(Line, P + 2, Length(Line));
      if (Length(Line) > 0) and (Line[Length(Line)] = '"') then
        SetLength(Line, Length(Line) - 1);
      if IsSid(Line) then
        UserSid := Line;
    end;
    // High or System mandatory level: Setup was started from an elevated process, so runasoriginaluser would start Crown elevated.
    for I := 1 to GetArrayLength(Lines) - 1 do
      if (Pos('"S-1-16-12288"', Lines[I]) > 0) or (Pos('"S-1-16-16384"', Lines[I]) > 0) then
        OriginalUserElevated := True;
  end;
  if UserSid = '' then
    Log('Could not read the SID of the user who started Setup; Crown will ask for TUN rights itself')
  else
    Log('Granting the elevated core to ' + UserSid);
  if OriginalUserElevated then
    Log('Setup was started elevated; Crown is not started afterwards, as it would keep asking for administrator rights');
end;

function GrantUserSid(Param: String): String;
begin
  ReadOriginalUser;
  Result := UserSid;
end;

function CanGrantCore: Boolean;
begin
  Result := GrantUserSid('') <> '';
end;

// An elevated Crown remembers it (windows_set_admin) and asks for UAC at every later start.
function CanStartAsUser: Boolean;
begin
  ReadOriginalUser;
  Result := not OriginalUserElevated;
end;

function RestartAfterSilentUpdate: Boolean;
begin
  Result := WizardSilent and CrownWasRunning and CanStartAsUser;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    InstallFinished := True;
end;

// An install that failed or was cancelled after PrepareToInstall closed Crown would otherwise leave the user without VPN.
procedure DeinitializeSetup;
var
  Code: Integer;
begin
  if CrownWasRunning and not InstallFinished and CanStartAsUser and FileExists(ExpandConstant('{app}\Crown.exe')) then
    ExecAsOriginalUser(ExpandConstant('{app}\Crown.exe'), '-tray', '', SW_SHOWNORMAL, ewNoWait, Code);
end;

// Crown writes these at runtime; an entry that points at another copy by now belongs to that copy.
function PointsAtApp(const SubKey: String): Boolean;
var
  Command: String;
begin
  Result := RegQueryStringValue(HKEY_CURRENT_USER, SubKey + '\shell\open\command', '', Command) and
    (Pos(Lowercase(ExpandConstant('{app}\Crown.exe')), Lowercase(Command)) > 0);
end;

procedure RemoveOpenWith(const Ext: String);
begin
  RegDeleteValue(HKEY_CURRENT_USER, 'Software\Classes\' + Ext + '\OpenWithProgids', 'Crown.Config');
end;

procedure RemoveAssociations;
var
  Command: String;
begin
  if PointsAtApp('Software\Classes\crown') then
    RegDeleteKeyIncludingSubkeys(HKEY_CURRENT_USER, 'Software\Classes\crown');
  if PointsAtApp('Software\Classes\Applications\Crown.exe') then
    RegDeleteKeyIncludingSubkeys(HKEY_CURRENT_USER, 'Software\Classes\Applications\Crown.exe');
  // Left when Crown never started to move it into its logon task.
  if RegQueryStringValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Crown', Command) and
     (Pos(Lowercase(ExpandConstant('{app}\Crown.exe')), Lowercase(Command)) > 0) then
    RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'Crown');
  if not PointsAtApp('Software\Classes\Crown.Config') then
    Exit;
  RegDeleteKeyIncludingSubkeys(HKEY_CURRENT_USER, 'Software\Classes\Crown.Config');
  RemoveOpenWith('.json');
  RemoveOpenWith('.conf');
  RemoveOpenWith('.yaml');
  RemoveOpenWith('.yml');
  RemoveOpenWith('.ini');
  RemoveOpenWith('.txt');
end;

// Crown writes these to HKLM when it runs elevated or grants the core; ThroneCore.exe's key may belong to Throne instead.
procedure RemoveCrashDumpKey(const ExeName: String);
var
  SubKey, Folder: String;
begin
  SubKey := 'SOFTWARE\Microsoft\Windows\Windows Error Reporting\LocalDumps\' + ExeName;
  if not RegQueryStringValue(HKEY_LOCAL_MACHINE, SubKey, 'DumpFolder', Folder) then
    Exit;
  Folder := Lowercase(AddBackslash(Folder));
  if (Pos(AppPrefix, Folder) = 1) or (Pos(Lowercase(ExpandConstant('{localappdata}\Crown\')), Folder) = 1) then
    RegDeleteKeyIncludingSubkeys(HKEY_LOCAL_MACHINE, SubKey);
end;

// As the uninstalling user without administrator rights: the folder is the user's own, so an elevated delete could be steered
// through a junction swapped in mid-way into folders only administrators may change. A limited-rights task runs it instead.
// The path comes from the user's shell folders, which the user can change: it goes into the command line only when plain.
function DeleteAsUser(const Dir: String): Boolean;
var
  Task, Schtasks: String;
  Code, I: Integer;
begin
  Result := not DirExists(Dir);
  if Result then
    Exit;
  if not IsPlainPath(Dir) or (CompareText(ExtractFileName(Dir), 'Crown') <> 0) then
  begin
    Log('Not removing ' + Dir + ': unexpected path');
    Exit;
  end;
  Task := 'Crown uninstall ' + GetDateTimeString('yyyymmddhhnnsszzz', #0, #0);
  Schtasks := ExpandConstant('{sys}\schtasks.exe');
  if not Exec(Schtasks, '/Create /F /TN "' + Task + '" /SC ONCE /ST 00:00 /RL LIMITED /TR "cmd.exe /d /c rd /s /q \"' + Dir + '\""',
              '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
  begin
    Log('Could not schedule the removal of ' + Dir);
    Exit;
  end;
  if Exec(Schtasks, '/Run /TN "' + Task + '"', '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) then
    for I := 1 to 120 do
    begin
      if not DirExists(Dir) then
        Break;
      Sleep(250);
    end;
  Exec(Schtasks, '/Delete /F /TN "' + Task + '"', '', SW_HIDE, ewWaitUntilTerminated, Code);
  Result := not DirExists(Dir);
  if not Result then
    Log('Could not remove ' + Dir);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  App: String;
begin
  App := ExpandConstant('{app}');
  if CurUninstallStep = usUninstall then
  begin
    CloseCrown;
    RemoveAssociations;
    RemoveCrashDumpKey('Crown.exe');
    RemoveCrashDumpKey('ThroneCore.exe');
    // A silent uninstall keeps the data: deleting it needs an explicit Yes.
    if SuppressibleMsgBox(CustomMessage('DeleteUserData'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) = IDYES then
    begin
      // Where Crown keeps its data when its own folder is not writable, as under Program Files (Qt's AppConfigLocation).
      if not DeleteAsUser(ExpandConstant('{localappdata}\Crown')) then
        SuppressibleMsgBox(FmtMessage(CustomMessage('DataLeft'), [ExpandConstant('{localappdata}\Crown')]), mbInformation, MB_OK, IDOK);
      // Only an elevated Crown can have written its config next to the exe; under Program Files only administrators can.
      if FileExists(App + '\config\crown.db') then
        DelTree(App + '\config', True, True, True);
    end;
  end;
end;
