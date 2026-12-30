; NetMode - Inno Setup installer script
; ---------------------------------------------------------------------------
; Builds NetMode-Setup.exe, the official Windows release format for NetMode.
;
; What this script provides:
;   * Default install path: {autopf}\NetMode (Program Files\NetMode)
;   * Start Menu shortcut and an optional Desktop shortcut
;   * A proper uninstaller entry ("Apps & features" / Control Panel)
;   * Per-user install option via PrivilegesRequiredOverridesAllowed=dialog
;   * App icon from installer\assets\NetMode.ico (multi-size 16-256 px .ico)
;   * Installs the GUI executable as NetMode.exe (built with -H=windowsgui and
;     an embedded icon + version resource from rsrc_windows_amd64.syso)
;
; Build (Inno Setup 6 required, https://jrsoftware.org/isinfo.php):
;   iscc installer\NetMode.iss /DAppVersion=0.2.0
; Output: dist\installer\NetMode-Setup.exe
;
; CI: the windows-installer job in .github/workflows/build.yml builds
; core\dist\NetMode.exe and runs the command above on windows-latest.
; ---------------------------------------------------------------------------

#ifndef AppVersion
  #define AppVersion "0.2.0"
#endif

#define AppName "NetMode"
#define AppPublisher "anormal-kim"
#define AppExeName "NetMode.exe"
#define AppURL "https://github.com/anormal-kim/NetMode"
#define AppIdValue "{{8E6F2C6D-4C25-4B8E-9A5B-2F1D6B7A9C10}"

[Setup]
; AppId must stay constant across releases so upgrades replace the old version
; cleanly instead of installing side by side.
AppId={#AppIdValue}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
AppPublisherURL={#AppURL}
AppSupportURL={#AppURL}/issues
AppUpdatesURL={#AppURL}/releases
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
; Administrators install for all users by default; regular users can choose a
; per-user install from the dialog.
PrivilegesRequired=admin
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\dist\installer
OutputBaseFilename=NetMode-Setup
SetupIconFile=assets\NetMode.ico
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayName={#AppName}
UninstallDisplayIcon={app}\{#AppExeName}

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
; The GUI executable built by the windows-installer CI job (or manually with
; `go build ... -o dist\NetMode.exe` from the core folder).
Source: "..\core\dist\NetMode.exe"; DestDir: "{app}"; DestName: "{#AppExeName}"; Flags: ignoreversion

[Icons]
; Start Menu shortcut
Name: "{group}\{#AppName}"; Filename: "{app}\{#AppExeName}"
Name: "{group}\Uninstall {#AppName}"; Filename: "{uninstallexe}"
; Optional Desktop shortcut (unchecked by default; see [Tasks])
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExeName}"; Tasks: desktopicon

[Run]
; Offer to launch NetMode after installation finishes.
Filename: "{app}\{#AppExeName}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent
