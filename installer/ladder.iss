; ladder 桌面端安装包（per-user 安装，无需管理员；运行 exe 因 TUN 需要会提权）
#define MyAppName "ladder"
#define MyAppVersion "0.4.0"
#define MyAppExeName "ladder.exe"

[Setup]
AppId={{6B2F9A41-7C3E-4D85-9E17-2F5A8C9D0E11}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher=ladder-tool
DefaultDirName={localappdata}\Programs\ladder-tool
DefaultGroupName=ladder
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=ladder-setup-{#MyAppVersion}
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
SetupIconFile=..\assets\icon.ico
UninstallDisplayIcon={app}\{#MyAppExeName}
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=yes

[Languages]
Name: "chinesesimplified"; MessagesFile: "ChineseSimplified.isl"

[Files]
Source: "..\dist\ladder-windows\*"; DestDir: "{app}"; Excludes: "data\*"; Flags: recursesubdirs ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "立即启动 {#MyAppName}"; Flags: nowait postinstall skipifsilent

; 卸载只移除程序文件；{app}\data（订阅/设置/画像/日志）保留，便于重装恢复