; NetMode - Inno Setup installer script (scaffold)
; ---------------------------------------------------------------------------
; Builds NetMode-Setup.exe, the official Windows release format for NetMode.
;
; What this scaffold already provides:
;   * Default install path: {autopf}\NetMode (Program Files\NetMode)
;   * Start Menu shortcut and an optional Desktop shortcut
;   * A proper uninstaller entry ("Apps & features" / Control Panel)
;   * Per-user install option via PrivilegesRequiredOverridesAllowed=dialog
;
; What is intentionally left for the GUI release (v0.2):
;   * APP ICON: add a multi-size Windows icon at installer\assets\NetMode.ico
;     and uncomment the SetupIconFile line in [Setup] below.
;   * FINAL GUI EXE: point the [Files] Source line at the GUI build output
;     (for example ..\core\dist\NetMode.exe) and keep AppExeName in sync.
;     Until then the Source line uses the current CLI build output
;     (core\dist\netmode-windows-amd64.exe), renamed to NetMode.exe on install.
;
; Build (Inno Setup 6 required, https://jrsoftware.org/isinfo.php):
;   iscc installer\NetMode.iss /DAppVersion=0.1.0
; Output: dist\installer\NetMode-Setup.exe
; ---------------------------------------------------------------------------

#ifndef AppVersion
  #define AppVersion "0.1.0"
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
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayName={#AppName}
UninstallDisplayIcon={app}\{#AppExeName}
; TODO(v0.2): add installer\assets\NetMode.ico and uncomment the next line.
; SetupIconFile=assets\NetMode.ico

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
; TODO(v0.2): replace this placeholder with the final GUI executable, e.g.
;   Source: "..\core\dist\NetMode.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\core\dist\netmode-windows-amd64.exe"; DestDir: "{app}"; DestName: "{#AppExeName}"; Flags: ignoreversion

[Icons]
; Start Menu shortcut
Name: "{group}\{#AppName}"; Filename: "{app}\{#AppExeName}"
Name: "{group}\Uninstall {#AppName}"; Filename: "{uninstallexe}"
; Optional Desktop shortcut (unchecked by default; see [Tasks])
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExeName}"; Tasks: desktopicon

[Run]
; Offer to launch NetMode after installation finishes.
Filename: "{app}\{#AppExeName}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent
