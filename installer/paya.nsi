; Paya installer (NSIS 3, Unicode).
;
; makensis -DVERSION=0.1.0 -DBUILD=../build -DOUT=../build/PayaSetup-0.1.0.exe installer/paya.nsi
;
; BUILD must hold Paya.exe, paya-service.exe, paya-tray.exe, payactl.exe and
; MicrosoftEdgeWebview2Setup.exe (the WebView2 bootstrapper, installed only if missing).
;
; Installs per machine into Program Files, registers the Paya service, starts the tray at
; every sign-in, and adds Start menu and desktop shortcuts. Upgrading in place keeps the
; user's servers and settings (%ProgramData%\Paya). Silent: PayaSetup.exe /S

Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma

!ifndef VERSION
  !error "pass -DVERSION=x.y.z"
!endif
!ifndef BUILD
  !define BUILD "..\build"
!endif
!ifndef OUT
  !define OUT "${BUILD}\PayaSetup-${VERSION}.exe"
!endif

!define NAME "Paya"
!define PUBLISHER "Paya contributors"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Paya"
!define RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"
; WebView2 Runtime registration (per machine), see Microsoft's distribution guide.
!define WV2_KEY "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!include "MUI2.nsh"
!include "x64.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$PROGRAMFILES64\Paya"
InstallDirRegKey HKLM "${UNINST_KEY}" "InstallLocation"
RequestExecutionLevel admin
BrandingText "Paya ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Paya"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "Paya installer"
VIAddVersionKey "CompanyName" "${PUBLISHER}"
VIAddVersionKey "LegalCopyright" "GPL-3.0"

!define MUI_ICON "..\app\build\windows\icon.ico"
!define MUI_UNICON "..\app\build\windows\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open Paya"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenPaya

!insertmacro MUI_PAGE_LICENSE "..\LICENSE"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "Paya needs 64-bit Windows 10 or 11."
    Abort
  ${EndIf}
  SetRegView 64
FunctionEnd

Function un.onInit
  SetRegView 64
FunctionEnd

; The installer runs elevated; Explorer starts the window as the signed-in user instead.
Function OpenPaya
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\Paya.exe"'
FunctionEnd

!macro CloseApps
  nsExec::Exec 'taskkill /f /im Paya.exe'
  Pop $0
  nsExec::Exec 'taskkill /f /im paya-tray.exe'
  Pop $0
!macroend

Section "Paya" SecMain
  SectionIn RO
  SetShellVarContext all

  !insertmacro CloseApps
  ; Upgrade in place: the running service holds its exe open.
  ${If} ${FileExists} "$INSTDIR\paya-service.exe"
    DetailPrint "Stopping the Paya service..."
    nsExec::ExecToLog '"$INSTDIR\paya-service.exe" stop'
    Pop $0
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "${BUILD}\Paya.exe"
  File "${BUILD}\paya-service.exe"
  File "${BUILD}\paya-tray.exe"
  File "${BUILD}\payactl.exe"
  File "..\LICENSE"

  ; The window needs the WebView2 Runtime (present on almost every Windows 10/11 PC).
  ReadRegStr $0 HKLM "${WV2_KEY}" "pv"
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    DetailPrint "Installing the Microsoft WebView2 Runtime..."
    SetOutPath "$PLUGINSDIR"
    File "${BUILD}\MicrosoftEdgeWebview2Setup.exe"
    nsExec::ExecToLog '"$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install'
    Pop $0
    ${If} $0 != 0
      MessageBox MB_ICONEXCLAMATION "The Microsoft WebView2 Runtime could not be installed (code $0). The Paya service and tray work without it, but to open the Paya window, install it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"
    ${EndIf}
    SetOutPath "$INSTDIR"
  ${EndIf}

  DetailPrint "Registering the Paya service..."
  nsExec::ExecToLog '"$INSTDIR\paya-service.exe" install'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_ICONSTOP "The Paya service could not be registered (code $0). Paya cannot connect without it."
    Abort
  ${EndIf}

  ; The tray starts at every sign-in, for every user.
  WriteRegStr HKLM "${RUN_KEY}" "Paya" '"$INSTDIR\paya-tray.exe"'

  CreateShortcut "$SMPROGRAMS\Paya.lnk" "$INSTDIR\Paya.exe"
  CreateShortcut "$DESKTOP\Paya.lnk" "$INSTDIR\Paya.exe"

  WriteUninstaller "$INSTDIR\Uninstall Paya.exe"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayName" "Paya"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNINST_KEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\Paya.exe"
  WriteRegStr HKLM "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall Paya.exe"'
  WriteRegStr HKLM "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall Paya.exe" /S'
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKLM "${UNINST_KEY}" "EstimatedSize" "$0"

  ; Silent installs (updates) bring the tray back without asking.
  ${If} ${Silent}
    Exec '"$WINDIR\explorer.exe" "$INSTDIR\paya-tray.exe"'
  ${EndIf}
SectionEnd

Section "Uninstall"
  SetShellVarContext all
  !insertmacro CloseApps

  ; Stops the tunnel, removes the service and any kill switch filters.
  DetailPrint "Removing the Paya service..."
  nsExec::ExecToLog '"$INSTDIR\paya-service.exe" uninstall'
  Pop $0

  DeleteRegValue HKLM "${RUN_KEY}" "Paya"
  Delete "$SMPROGRAMS\Paya.lnk"
  Delete "$DESKTOP\Paya.lnk"

  Delete "$INSTDIR\Paya.exe"
  Delete "$INSTDIR\paya-service.exe"
  Delete "$INSTDIR\paya-tray.exe"
  Delete "$INSTDIR\payactl.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\Uninstall Paya.exe"
  RMDir "$INSTDIR"

  ${IfNot} ${Silent}
    MessageBox MB_YESNO|MB_DEFBUTTON2 "Also delete your Paya servers, subscriptions and settings?" IDNO keepdata
      RMDir /r "$APPDATA\Paya" ; ProgramData, with the all-users shell context
    keepdata:
  ${EndIf}

  DeleteRegKey HKLM "${UNINST_KEY}"
SectionEnd
