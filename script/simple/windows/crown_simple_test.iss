; Crown Simple test installer (FolkiDevv/CrownDesktop#309): installs the Simple Windows x64 test build (Crown.exe, the Go
; coordinator; CrownUI.exe; ThroneCore.exe) for the current user only, for test machines only. Built by
; script/simple/windows/build_installer.sh; see docs/design/migration/windows-test-installer.md.
;
; Isolated from the production installer (script/windows_installer.iss) and from Throne on purpose:
;   - its own AppId, name, icon, Start menu entry and output name, never a release asset's;
;   - no administrator rights: it never elevates and refuses a folder outside %LOCALAPPDATA%\Programs;
;   - it registers no crown:// link, no file association, no autostart, no scheduled task, no service, no firewall rule,
;     no TUN grant and touches no network setting: the only registry key it writes is its own uninstall entry in HKCU;
;   - it installs only into a new or empty folder, or into a folder its own earlier install marked; it never replaces
;     anything else and never deletes user data (the coordinator keeps its data in %LOCALAPPDATA%\crown-simple-stand);
;   - it closes only the Crown.exe, CrownUI.exe and ThroneCore.exe that run from its own folder, and only by asking the
;     coordinator to quit; it never terminates a process, and refuses to go on while one of them still runs;
;   - an update that fails or is cancelled puts the earlier files back from a copy taken before anything changed.

#ifndef StageDir
  #error StageDir is required: the Crown folder of a script/build_simple.sh windows-x64 build
#endif
#ifndef IconFile
  #error IconFile is required: made by script/simple/windows/make_test_icon.ps1
#endif
#ifndef AppVersion
  #define AppVersion "0.0.0-test"
#endif
#ifndef BuildCommit
  #define BuildCommit "unknown"
#endif

#if !FileExists(AddBackslash(StageDir) + "Crown.exe") || !FileExists(AddBackslash(StageDir) + "CrownUI.exe") || !FileExists(AddBackslash(StageDir) + "ThroneCore.exe")
  #error StageDir must hold Crown.exe, CrownUI.exe and ThroneCore.exe
#endif
#if FileExists(AddBackslash(StageDir) + "Qt6Core.dll") || DirExists(AddBackslash(StageDir) + "config") || DirExists(AddBackslash(StageDir) + "update")
  #error StageDir holds Qt files or user data: it is not a Simple test build
#endif

; Neither Crown's {53CF6AA5-...} nor Throne's {29950A94-...}: with either, this installer would upgrade, and its
; uninstaller remove, that product.
#define AppGuid "AFBDBDDE-602F-4E65-AED6-F66C93E10D00"
#define AppTitle "Crown Simple Test"
#define MarkerName ".crown-simple-test-install"
#define IconName "crown-simple-test.ico"

[Setup]
AppId={{{#AppGuid}}
AppName={#AppTitle}
AppVersion={#AppVersion}
AppVerName={#AppTitle} {#AppVersion}
AppPublisher=Crown (test build)
AppComments=Test build {#BuildCommit}, not a release
VersionInfoVersion=0.0.0.0
VersionInfoProductName={#AppTitle}
VersionInfoDescription={#AppTitle} Setup
VersionInfoCopyright=Crown
OutputBaseFilename=Crown-simple-test-setup-windows-x64
SetupIconFile={#IconFile}
UninstallDisplayName={#AppTitle}
UninstallDisplayIcon={app}\{#IconName}
WizardStyle=modern
; Per user, never elevated; /ALLUSERS and the elevation dialog are not offered.
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=
DefaultDirName={userpf}\{#AppTitle}
DisableDirPage=no
; PrepareToInstall decides about an existing folder, with the marker of an earlier install.
DirExistsWarning=no
DisableProgramGroupPage=yes
DisableReadyPage=no
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
; PrepareToInstall asks the coordinator to quit; Restart Manager would close or kill processes itself.
CloseApplications=no
RestartApplications=no
ChangesAssociations=no
ChangesEnvironment=no
SetupMutex=CrownSimpleTestSetup-{#AppGuid}
ShowLanguageDialog=no
Compression=lzma2/max
SolidCompression=yes
LZMAUseSeparateProcess=yes
SetupLogging=yes

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ru"; MessagesFile: "compiler:Languages\Russian.isl"

[CustomMessages]
en.ShortcutName=Crown Simple (test)
ru.ShortcutName=Crown Simple (тест)
en.ShortcutComment=Crown Simple test build, not a release
ru.ShortcutComment=Тестовая сборка Crown Simple, не выпуск
en.NotUserFolder=The test build installs only into a folder inside %1, for the current user.
ru.NotUserFolder=Тестовая сборка устанавливается только в папку внутри %1, для текущего пользователя.
en.BadPath=This folder cannot be used: %1
ru.BadPath=Эту папку нельзя использовать: %1
en.ReparsePoint=The folder or one of its parents is a link or a junction: %1
ru.ReparsePoint=Папка или одна из родительских папок — ссылка или точка соединения: %1
en.NotOurs=The folder is not empty and was not made by this test installer:%n%1%n%nChoose a new or empty folder. Nothing was changed.
ru.NotOurs=Папка не пуста и создана не этим тестовым установщиком:%n%1%n%nВыберите новую или пустую папку. Ничего не изменено.
en.StillRunning=Crown Simple test from this folder is still running:%n%1%n%nClose it (Exit in its window or tray), then try again. Setup does not terminate it.
ru.StillRunning=Тестовая Crown Simple из этой папки ещё работает:%n%1%n%nЗакройте её (команда «Выход» в окне или в трее) и повторите. Установщик не завершает её принудительно.
en.BackupFailed=Setup could not copy the installed files for a rollback, so it changed nothing.
ru.BackupFailed=Не удалось сохранить копию установленных файлов для возврата, поэтому ничего не изменено.
en.RestoreFailed=Setup could not put back all earlier files. The copy is kept here:%n%1
ru.RestoreFailed=Не удалось вернуть все прежние файлы. Копия сохранена здесь:%n%1
en.UninstallRunning=Crown Simple test from this folder is still running. Close it, then uninstall again.
ru.UninstallRunning=Тестовая Crown Simple из этой папки ещё работает. Закройте её и повторите удаление.

[Files]
; ignoreversion: the test binaries carry no version resource, and an update must always replace them.
Source: "{#StageDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#IconFile}"; DestDir: "{app}"; DestName: "{#IconName}"; Flags: ignoreversion

[Icons]
; The current user's Start menu only, under a name and an icon of its own.
Name: "{userprograms}\{cm:ShortcutName}"; Filename: "{app}\Crown.exe"; WorkingDir: "{app}"; IconFilename: "{app}\{#IconName}"; Comment: "{cm:ShortcutComment}"

[UninstallDelete]
; Written by CurStepChanged after a finished install; everything else the uninstaller removes is what [Files] installed.
Type: files; Name: "{app}\{#MarkerName}"

[Run]
; A silent update starts again, in the tray, the coordinator it asked to quit.
Filename: "{app}\Crown.exe"; Parameters: "-tray"; WorkingDir: "{app}"; Flags: nowait; Check: RestartAfterSilentUpdate
Filename: "{app}\Crown.exe"; WorkingDir: "{app}"; Description: "{cm:LaunchProgram,{#AppTitle}}"; Flags: postinstall nowait skipifsilent unchecked

[Code]
const
  SYNCHRONIZE = $00100000;
  WAIT_TIMEOUT = $102;
  INVALID_FILE_ATTRIBUTES = $FFFFFFFF;
  QuitWaitMs = 20000;

type
  TPidList = array of DWORD;

var
  // Set when this Setup asked the coordinator of {app} to quit: it is started again afterwards, whatever the outcome.
  QuitSent: Boolean;
  InstallFinished: Boolean;
  BackupDir: String;
  BackupMade: Boolean;

function OpenProcess(Access: DWORD; Inherit: BOOL; ProcessId: DWORD): THandle;
  external 'OpenProcess@kernel32.dll stdcall';
function WaitForSingleObject(Handle: THandle; Milliseconds: DWORD): DWORD;
  external 'WaitForSingleObject@kernel32.dll stdcall';
function CloseHandle(Handle: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';
function GetFileAttributes(Path: String): DWORD;
  external 'GetFileAttributesW@kernel32.dll stdcall';
function GetTickCount: DWORD;
  external 'GetTickCount@kernel32.dll stdcall';

// ---- Paths ----

function AppDir: String;
begin
  Result := RemoveBackslashUnlessRoot(ExpandConstant('{app}'));
end;

function AppPrefix: String;
begin
  Result := Lowercase(AddBackslash(AppDir));
end;

function MarkerFile: String;
begin
  Result := AddBackslash(AppDir) + '{#MarkerName}';
end;

// A full path with no relative parts and none of the characters cmd.exe or a command line give a meaning to.
function IsPlainPath(const Path: String): Boolean;
var
  I: Integer;
begin
  Result := (Length(Path) > 3) and (CompareText(ExpandFileName(Path), Path) = 0) and (Pos('\..', Path) = 0) and
    (Pos('\.\', Path) = 0) and (Pos('\\', Copy(Path, 2, Length(Path))) = 0);
  if Result then
    for I := 1 to Length(Path) do
      if Pos(Path[I], '"%&^|<>!;') > 0 then
      begin
        Result := False;
        Exit;
      end;
end;

function IsReparsePoint(const Path: String): Boolean;
var
  Attr: DWORD;
begin
  Attr := GetFileAttributes(Path);
  Result := (Attr <> INVALID_FILE_ATTRIBUTES) and ((Attr and FILE_ATTRIBUTE_REPARSE_POINT) <> 0);
end;

// The folder, and every existing parent up to and including %LOCALAPPDATA%: none may be a link or a junction, so the
// files never land in a folder that belongs to something else.
function FirstReparsePoint(const Dir, Stop: String): String;
var
  Cur, Parent: String;
begin
  Result := '';
  Cur := Dir;
  while Cur <> '' do
  begin
    if IsReparsePoint(Cur) then
    begin
      Result := Cur;
      Exit;
    end;
    if CompareText(Cur, Stop) = 0 then
      Exit;
    Parent := RemoveBackslashUnlessRoot(ExtractFileDir(Cur));
    if CompareText(Parent, Cur) = 0 then
      Exit;
    Cur := Parent;
  end;
end;

function IsDirEmpty(const Dir: String): Boolean;
var
  FindRec: TFindRec;
begin
  Result := True;
  if FindFirst(AddBackslash(Dir) + '*', FindRec) then
  try
    repeat
      if (FindRec.Name <> '.') and (FindRec.Name <> '..') then
      begin
        Result := False;
        Exit;
      end;
    until not FindNext(FindRec);
  finally
    FindClose(FindRec);
  end;
end;

function HasOurMarker(const Dir: String): Boolean;
var
  S: AnsiString;
begin
  Result := LoadStringFromFile(AddBackslash(Dir) + '{#MarkerName}', S) and (Pos('{#AppGuid}', String(S)) > 0);
end;

// '' when the chosen folder may be used, otherwise the reason. WizardDirValue: on the folder page {app} may still be the
// previous value; in PrepareToInstall both are the same.
function CheckTarget: String;
var
  Root, App, Leaf, Link: String;
begin
  Result := '';
  Root := RemoveBackslashUnlessRoot(ExpandConstant('{userpf}'));
  App := RemoveBackslashUnlessRoot(WizardDirValue);
  if not IsPlainPath(App) then
  begin
    Result := FmtMessage(CustomMessage('BadPath'), [App]);
    Exit;
  end;
  if (Pos(Lowercase(AddBackslash(Root)), Lowercase(App)) <> 1) or (CompareText(App, Root) = 0) then
  begin
    Result := FmtMessage(CustomMessage('NotUserFolder'), [Root]);
    Exit;
  end;
  // The names production installs and data folders use: never shared with the test build even when empty.
  Leaf := Lowercase(ExtractFileName(App));
  if (Leaf = 'crown') or (Leaf = 'throne') or (Leaf = 'crown-simple-stand') or (Leaf = 'crown-ipc-297') then
  begin
    Result := FmtMessage(CustomMessage('BadPath'), [App]);
    Exit;
  end;
  Link := FirstReparsePoint(App, RemoveBackslashUnlessRoot(ExpandConstant('{localappdata}')));
  if Link <> '' then
  begin
    Result := FmtMessage(CustomMessage('ReparsePoint'), [Link]);
    Exit;
  end;
  if FileExists(App) then
    Result := FmtMessage(CustomMessage('BadPath'), [App])
  else if DirExists(App) and not IsDirEmpty(App) and not HasOurMarker(App) then
    Result := FmtMessage(CustomMessage('NotOurs'), [App]);
end;

// ---- Processes of this install ----

function IsOurs(const ExePath: String): Boolean;
begin
  Result := Lowercase(ExtractFilePath(ExePath)) = AppPrefix;
end;

function ListContains(const Pids: TPidList; Pid: DWORD): Boolean;
var
  I: Integer;
begin
  Result := False;
  for I := 0 to GetArrayLength(Pids) - 1 do
    if Pids[I] = Pid then
    begin
      Result := True;
      Exit;
    end;
end;

// Crown.exe, CrownUI.exe and ThroneCore.exe started from this install's folder: the production Crown and Throne ship
// executables of the same names. Coordinators lists the Crown.exe among them, Names describes all for a message.
function FindOurProcesses(var All, Coordinators: TPidList; var Names: String): Boolean;
var
  Locator, Service, Processes, Process: Variant;
  ExePath, Name: String;
  I, N: Integer;
begin
  SetArrayLength(All, 0);
  SetArrayLength(Coordinators, 0);
  Names := '';
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Service := Locator.ConnectServer('.', 'root\CIMV2');
    Processes := Service.ExecQuery('SELECT ProcessId, Name, ExecutablePath FROM Win32_Process WHERE ' +
      'Name = ''Crown.exe'' OR Name = ''CrownUI.exe'' OR Name = ''ThroneCore.exe''');
    for I := 0 to Processes.Count - 1 do
    begin
      Process := Processes.ItemIndex(I);
      if not VarIsNull(Process.ExecutablePath) then
      begin
        // Pascal Script converts a Variant to String on assignment, not when it is passed as a String parameter.
        ExePath := Process.ExecutablePath;
        if IsOurs(ExePath) then
        begin
          Name := Process.Name;
          N := GetArrayLength(All);
          SetArrayLength(All, N + 1);
          All[N] := Process.ProcessId;
          Names := Names + Name + ' (' + IntToStr(All[N]) + ')' + #13#10;
          if CompareText(Name, 'Crown.exe') = 0 then
          begin
            N := GetArrayLength(Coordinators);
            SetArrayLength(Coordinators, N + 1);
            Coordinators[N] := All[GetArrayLength(All) - 1];
          end;
        end;
      end;
    end;
  except
    Log('Could not list processes: ' + GetExceptionMessage);
    // Unknown is treated as running: nothing is replaced under a program that may be using it.
    Names := 'unknown' + #13#10;
    SetArrayLength(All, 1);
    All[0] := 0;
  end;
  Result := GetArrayLength(All) > 0;
end;

// The PID of the coordinator that owns the stand: core/crown/desktop writes "<pid> <token>" to
// %LOCALAPPDATA%\crown-simple-stand\owner and keeps it open and locked while it runs. 0 when unknown.
function StandOwnerPid: DWORD;
var
  S: AnsiString;
  Line: String;
  P: Integer;
begin
  Result := 0;
  if not LoadStringFromLockedFile(ExpandConstant('{localappdata}\crown-simple-stand\owner'), S) then
    Exit;
  Line := Trim(String(S));
  P := Pos(' ', Line);
  if P > 1 then
    Result := StrToIntDef(Copy(Line, 1, P - 1), 0);
end;

procedure WaitForExit(const Pids: TPidList; TimeoutMs: Integer);
var
  Handle: THandle;
  Deadline, Start, Left: Integer;
  I: Integer;
begin
  Deadline := TimeoutMs;
  for I := 0 to GetArrayLength(Pids) - 1 do
  begin
    if Pids[I] = 0 then
      Continue;
    Handle := OpenProcess(SYNCHRONIZE, False, Pids[I]);
    if Handle <> 0 then
    begin
      Left := Deadline;
      if Left < 0 then
        Left := 0;
      Start := GetTickCount;
      if WaitForSingleObject(Handle, Left) = WAIT_TIMEOUT then
        Deadline := 0
      else
        Deadline := Deadline - (GetTickCount - Start);
      CloseHandle(Handle);
    end;
  end;
end;

// True when nothing of this install runs (any more). Asks the coordinator to quit only when it is the stand's owner, so
// "-quit", which goes to whichever coordinator owns the stand, never reaches a coordinator of another folder.
function StopOurApp(var Names: String): Boolean;
var
  All, Coordinators: TPidList;
  Owner: DWORD;
  Code: Integer;
begin
  Result := not FindOurProcesses(All, Coordinators, Names);
  if Result then
    Exit;
  Owner := StandOwnerPid;
  if (Owner <> 0) and ListContains(Coordinators, Owner) then
  begin
    Log('Asking the coordinator ' + IntToStr(Owner) + ' of ' + AppDir + ' to quit');
    QuitSent := True;
    if not Exec(AddBackslash(AppDir) + 'Crown.exe', '-quit', AppDir, SW_HIDE, ewWaitUntilTerminated, Code) then
      Log('Could not run Crown.exe -quit')
    else
      Log('Crown.exe -quit exited with ' + IntToStr(Code));
    WaitForExit(All, QuitWaitMs);
  end
  else
    Log('The stand owner (' + IntToStr(Owner) + ') is not a coordinator of ' + AppDir + '; not asking it to quit');
  Result := not FindOurProcesses(All, Coordinators, Names);
  if not Result then
    Log('Still running from ' + AppDir + ':' + #13#10 + Names);
end;

// ---- Rollback copy ----

// Copies the tree, links and junctions excluded (none can be there: CheckTarget refused them for {app} itself).
function CopyTree(const Src, Dst: String): Boolean;
var
  FindRec: TFindRec;
  S, D: String;
begin
  Result := ForceDirectories(Dst);
  if not Result then
  begin
    Log('Could not create ' + Dst);
    Exit;
  end;
  if FindFirst(AddBackslash(Src) + '*', FindRec) then
  try
    repeat
      if (FindRec.Name = '.') or (FindRec.Name = '..') then
        Continue;
      S := AddBackslash(Src) + FindRec.Name;
      D := AddBackslash(Dst) + FindRec.Name;
      if (FindRec.Attributes and FILE_ATTRIBUTE_REPARSE_POINT) <> 0 then
      begin
        Log('Skipping the link ' + S);
        Continue;
      end;
      if (FindRec.Attributes and FILE_ATTRIBUTE_DIRECTORY) <> 0 then
      begin
        if not CopyTree(S, D) then
          Result := False;
      end
      else if not FileCopy(S, D, False) then
      begin
        Log('Could not copy ' + S + ' to ' + D);
        Result := False;
      end;
    until not FindNext(FindRec);
  finally
    FindClose(FindRec);
  end;
end;

// Before anything changes: a copy of the earlier install in the user's own %TEMP%. An install that fails or is cancelled
// puts it back; Inno Setup's own rollback only deletes new files and leaves replaced ones replaced.
function MakeBackup: Boolean;
begin
  Result := True;
  if not DirExists(AppDir) or IsDirEmpty(AppDir) then
    Exit;
  BackupDir := AddBackslash(GetTempDir) + 'crown-simple-test-rollback-' + GetDateTimeString('yyyymmddhhnnsszzz', #0, #0);
  Log('Copying ' + AppDir + ' to ' + BackupDir);
  Result := CopyTree(AppDir, BackupDir);
  if Result then
    BackupMade := True
  else
  begin
    DelTree(BackupDir, True, True, True);
    BackupDir := '';
  end;
end;

procedure DropBackup;
begin
  if BackupMade then
  begin
    if not DelTree(BackupDir, True, True, True) then
      Log('Could not remove the rollback copy ' + BackupDir);
    BackupMade := False;
  end;
end;

procedure RestoreBackup;
begin
  if not BackupMade then
    Exit;
  Log('Putting back ' + AppDir + ' from ' + BackupDir);
  if CopyTree(BackupDir, AppDir) then
    DropBackup
  else
    SuppressibleMsgBox(FmtMessage(CustomMessage('RestoreFailed'), [BackupDir]), mbError, MB_OK, IDOK);
end;

// ---- Setup events ----

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Reason: String;
begin
  Result := True;
  if CurPageID = wpSelectDir then
  begin
    Reason := CheckTarget;
    if Reason <> '' then
    begin
      SuppressibleMsgBox(Reason, mbError, MB_OK, IDOK);
      Result := False;
    end;
  end;
end;

// Also runs for a silent install and for /DIR=, which skip the folder page.
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Names: String;
begin
  Result := CheckTarget;
  if Result <> '' then
    Exit;
  if IsAdmin then
    Log('Setup runs elevated; it still installs for this user only and asks for nothing more');
  if not StopOurApp(Names) then
  begin
    Result := FmtMessage(CustomMessage('StillRunning'), [Names]);
    Exit;
  end;
  if not MakeBackup then
    Result := CustomMessage('BackupFailed');
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    if not SaveStringToFile(MarkerFile, '{#AppGuid}' + #13#10 + 'Crown Simple test install, see crown-simple-test.txt' + #13#10, False) then
      Log('Could not write ' + MarkerFile);
    InstallFinished := True;
    DropBackup;
  end;
end;

function RestartAfterSilentUpdate: Boolean;
begin
  Result := WizardSilent and QuitSent;
end;

// After a failed or cancelled install: Inno Setup has rolled back its own changes, the copy puts the earlier files back,
// and a coordinator that was asked to quit starts again as it was.
procedure DeinitializeSetup;
var
  Code: Integer;
begin
  if InstallFinished then
    Exit;
  RestoreBackup;
  if QuitSent and FileExists(AddBackslash(AppDir) + 'Crown.exe') then
    Exec(AddBackslash(AppDir) + 'Crown.exe', '-tray', AppDir, SW_SHOWNORMAL, ewNoWait, Code);
end;

// ---- Uninstall ----

// Removes only what [Files], [Icons] and the marker put there; the coordinator's data in
// %LOCALAPPDATA%\crown-simple-stand and any other file in the folder stay.
function InitializeUninstall: Boolean;
var
  Names: String;
begin
  Result := StopOurApp(Names);
  if not Result then
    SuppressibleMsgBox(CustomMessage('UninstallRunning') + #13#10#13#10 + Names, mbError, MB_OK, IDOK);
end;
