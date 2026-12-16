; Armarium for Windows: a per-user install (no administrator rights) of the
; tray app and the command line. Build with
;   iscc /DMyAppVersion=X.Y.Z /DSourceDir=<folder with Armarium.exe and cli\armarium.exe> packaging\windows\armarium.iss
; The AppId must never change: a newer installer finds the old install by it.

#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\dist\windows"
#endif

[Setup]
AppId={{8B4E1C52-6F3A-4D0B-9E7A-2C5F1A9D3E61}
AppName=Armarium
AppVersion={#MyAppVersion}
AppVerName=Armarium {#MyAppVersion}
AppPublisher=Gand
AppPublisherURL=https://armarium.skriv.ist/
AppSupportURL=https://github.com/c0ze/armarium/issues
AppUpdatesURL=https://github.com/c0ze/armarium/releases
DefaultDirName={localappdata}\Programs\Armarium
DisableDirPage=yes
DisableProgramGroupPage=yes
DisableReadyPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
AppMutex=ArmariumDesktopRunning
CloseApplications=yes
RestartApplications=no
SetupIconFile=..\icons\armarium.ico
UninstallDisplayIcon={app}\Armarium.exe
UninstallDisplayName=Armarium
OutputDir=..\..\dist
OutputBaseFilename=Armarium-Setup-{#MyAppVersion}-x64
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Files]
Source: "{#SourceDir}\Armarium.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\cli\armarium.exe"; DestDir: "{app}\cli"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "..\..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\Armarium"; Filename: "{app}\Armarium.exe"; Comment: "Your books and comics, served from this PC"

[Run]
Filename: "{app}\Armarium.exe"; Description: "Start Armarium"; Flags: postinstall nowait skipifsilent

[Code]
const
  RunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';
  // MB_SETFOREGROUND ($10000) or MB_TOPMOST ($40000): the uninstaller's questions come to the
  // front. Started from Settings > Installed apps, a question could otherwise
  // open behind the Settings window and the uninstall seemed to hang.
  InFront = $50000;

// The tray app holds a named mutex; ask it to close before files are removed.
function InitializeUninstall(): Boolean;
begin
  Result := True;
  while CheckForMutexes('ArmariumDesktopRunning') do
  begin
    if MsgBox('Armarium is still running. Quit it from its icon in the taskbar notification area, then click OK.',
      mbInformation, MB_OKCANCEL or InFront) = IDCANCEL then
    begin
      Result := False;
      Exit;
    end;
  end;
end;

// A single-quoted PowerShell string: single quotes inside are doubled.
function PSQuote(const S: String): String;
var
  T: String;
begin
  T := S;
  StringChangeEx(T, '''', '''''', True);
  Result := '''' + T + '''';
end;

// PowerShell that sets $r to the inbound Windows Firewall rules for Armarium's
// programs. Clicking Allow in the firewall prompt makes two (TCP and UDP),
// named armarium.exe; Windows may store the path in lowercase or with
// %LOCALAPPDATA%, so both forms are compared, ignoring case.
function FirewallRules(): String;
var
  App: String;
begin
  App := ExpandConstant('{app}');
  Result := '$p = @(' + PSQuote(App + '\Armarium.exe') + ', ' + PSQuote(App + '\cli\armarium.exe') + ', ' +
    PSQuote('%LOCALAPPDATA%\Programs\Armarium\Armarium.exe') + ', ' +
    PSQuote('%LOCALAPPDATA%\Programs\Armarium\cli\armarium.exe') + '); ' +
    '$r = @(Get-NetFirewallApplicationFilter -ErrorAction Stop | ' +
    'Where-Object { ($p -contains $_.Program) -or ($p -contains [Environment]::ExpandEnvironmentVariables($_.Program)) } | ' +
    'Get-NetFirewallRule -ErrorAction Stop | Where-Object { $_.Direction -eq ''Inbound'' }); ';
end;

function PowerShell(): String;
begin
  Result := ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe');
end;

function PowerShellParams(const Script: String): String;
begin
  // The script has no double quotes, so it fits in one double-quoted argument.
  Result := '-NoProfile -NonInteractive -WindowStyle Hidden -Command "' + Script + '"';
end;

// Offers to remove the firewall rules. Reading them needs no administrator
// rights; removing them does, so that runs elevated and Windows asks first.
procedure RemoveFirewallRules();
var
  Code: Integer;
begin
  if UninstallSilent() then
    Exit;
  // Exit code 100 + the number of rules; anything else means they couldn't be read.
  if not Exec(PowerShell(), PowerShellParams('try { ' + FirewallRules() + 'exit (100 + $r.Count) } catch { exit 1 }'),
    '', SW_HIDE, ewWaitUntilTerminated, Code) then
  begin
    Log('Could not start PowerShell to read the firewall rules.');
    Exit;
  end;
  if Code <> 100 then
    Log(Format('Firewall rules check: exit code %d.', [Code]));
  if Code <= 100 then
    Exit;
  if MsgBox('Also remove the Windows Firewall rules that let other devices reach Armarium?' + #13#10#13#10 +
    'Windows will ask for permission.', mbConfirmation, MB_YESNO or InFront) <> IDYES then
    Exit;
  // Exit code 0: no rule is left.
  if ShellExec('runas', PowerShell(),
    PowerShellParams('try { ' + FirewallRules() + '$r | Remove-NetFirewallRule -ErrorAction Stop; ' + FirewallRules() + 'exit $r.Count } catch { exit 1 }'),
    '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) then
    Exit;
  Log(Format('Removing the firewall rules failed or was declined: code %d.', [Code]));
  MsgBox('The firewall rules are still there. To remove them yourself:' + #13#10#13#10 +
    'Open Windows Security, then Firewall & network protection, then Allow an app through firewall. ' +
    'Click Change settings, select armarium.exe and click Remove.', mbInformation, MB_OK or InFront);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Data: String;
begin
  if CurUninstallStep = usUninstall then
  begin
    RegDeleteValue(HKEY_CURRENT_USER, RunKey, 'Armarium');
    RemoveFirewallRules();
  end;
  if CurUninstallStep = usPostUninstall then
  begin
    Data := ExpandConstant('{localappdata}\Armarium');
    if DirExists(Data) and not UninstallSilent() then
      if MsgBox('Also delete your Armarium settings and reading progress?' + #13#10#13#10 +
        'Your book and comic files are not touched either way. Keep them if you might install Armarium again.',
        mbConfirmation, MB_YESNO or MB_DEFBUTTON2 or InFront) = IDYES then
        DelTree(Data, True, True, True);
  end;
end;
