; Pingo installer (NSIS 3, Unicode).
;
; makensis -DVERSION=0.1.0 -DBUILD=../build -DOUT=../build/PingoSetup-0.1.0.exe installer/pingo.nsi
;
; BUILD must hold Pingo.exe, pingo-service.exe, pingo-tray.exe, pingoctl.exe and
; MicrosoftEdgeWebview2Setup.exe (the WebView2 bootstrapper, installed only if missing).
;
; Installs per machine into Program Files, registers the Pingo service, starts the tray at
; every sign-in, and adds Start menu and desktop shortcuts. Upgrading in place keeps the
; user's servers and settings (%ProgramData%\Pingo). Silent: PingoSetup.exe /S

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
  !define OUT "${BUILD}\PingoSetup-${VERSION}.exe"
!endif

!define NAME "Pingo"
!define PUBLISHER "Pingo contributors"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Pingo"
!define RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"
; WebView2 Runtime registration (per machine), see Microsoft's distribution guide.
!define WV2_KEY "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!include "MUI2.nsh"
!include "x64.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$PROGRAMFILES64\Pingo"
InstallDirRegKey HKLM "${UNINST_KEY}" "InstallLocation"
RequestExecutionLevel admin
BrandingText "Pingo ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Pingo"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "Pingo installer"
VIAddVersionKey "CompanyName" "${PUBLISHER}"
VIAddVersionKey "LegalCopyright" "GPL-3.0"

!define MUI_ICON "..\app\build\windows\icon.ico"
!define MUI_UNICON "..\app\build\windows\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open Pingo"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenPingo

!insertmacro MUI_PAGE_LICENSE "..\LICENSE"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "Pingo needs 64-bit Windows 10 or 11."
    Abort
  ${EndIf}
  SetRegView 64
FunctionEnd

Function un.onInit
  SetRegView 64
FunctionEnd

; The installer runs elevated; Explorer starts the window as the signed-in user instead.
Function OpenPingo
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\Pingo.exe"'
FunctionEnd

!macro CloseApps
  nsExec::Exec 'taskkill /f /im Pingo.exe'
  Pop $0
  nsExec::Exec 'taskkill /f /im pingo-tray.exe'
  Pop $0
!macroend

Section "Pingo" SecMain
  SectionIn RO
  SetShellVarContext all

  !insertmacro CloseApps

  ; Pingo was called Paya until December 2026. Remove an old Paya install (service, kill switch
  ; filters, autostart, shortcuts, Apps entry); its data in ProgramData\Paya is moved over by
  ; the new service on its first start.
  ${If} ${FileExists} "$PROGRAMFILES64\Paya\paya-service.exe"
    DetailPrint "Removing the old Paya version..."
    nsExec::Exec 'taskkill /f /im Paya.exe'
    Pop $0
    nsExec::Exec 'taskkill /f /im paya-tray.exe'
    Pop $0
    ; "stop" leaves an upgrading marker in the data, so Pingo reconnects if Paya was connected.
    nsExec::ExecToLog '"$PROGRAMFILES64\Paya\paya-service.exe" stop'
    Pop $0
    nsExec::ExecToLog '"$PROGRAMFILES64\Paya\paya-service.exe" uninstall'
    Pop $0
    DeleteRegValue HKLM "${RUN_KEY}" "Paya"
    DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Paya"
    Delete "$SMPROGRAMS\Paya.lnk"
    Delete "$DESKTOP\Paya.lnk"
    RMDir /r "$PROGRAMFILES64\Paya"
  ${EndIf}

  ; Upgrade in place: the running service holds its exe open.
  ${If} ${FileExists} "$INSTDIR\pingo-service.exe"
    DetailPrint "Stopping the Pingo service..."
    nsExec::ExecToLog '"$INSTDIR\pingo-service.exe" stop'
    Pop $0
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "${BUILD}\Pingo.exe"
  File "${BUILD}\pingo-service.exe"
  File "${BUILD}\pingo-tray.exe"
  File "${BUILD}\pingoctl.exe"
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
      MessageBox MB_ICONEXCLAMATION "The Microsoft WebView2 Runtime could not be installed (code $0). The Pingo service and tray work without it, but to open the Pingo window, install it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"
    ${EndIf}
    SetOutPath "$INSTDIR"
  ${EndIf}

  DetailPrint "Registering the Pingo service..."
  nsExec::ExecToLog '"$INSTDIR\pingo-service.exe" install'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_ICONSTOP "The Pingo service could not be registered (code $0). Pingo cannot connect without it."
    Abort
  ${EndIf}

  ; The tray starts at every sign-in, for every user.
  WriteRegStr HKLM "${RUN_KEY}" "Pingo" '"$INSTDIR\pingo-tray.exe"'

  CreateShortcut "$SMPROGRAMS\Pingo.lnk" "$INSTDIR\Pingo.exe"
  CreateShortcut "$DESKTOP\Pingo.lnk" "$INSTDIR\Pingo.exe"

  ; pingo:// links (from a website or a chat) open the window with a subscription or a
  ; server filled in on the Add page; the user still presses Add.
  WriteRegStr HKLM "Software\Classes\pingo" "" "URL:Pingo"
  WriteRegStr HKLM "Software\Classes\pingo" "URL Protocol" ""
  WriteRegStr HKLM "Software\Classes\pingo\DefaultIcon" "" '"$INSTDIR\Pingo.exe",0'
  WriteRegStr HKLM "Software\Classes\pingo\shell\open\command" "" '"$INSTDIR\Pingo.exe" "%1"'

  WriteUninstaller "$INSTDIR\Uninstall Pingo.exe"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayName" "Pingo"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNINST_KEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\Pingo.exe"
  WriteRegStr HKLM "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall Pingo.exe"'
  WriteRegStr HKLM "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall Pingo.exe" /S'
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKLM "${UNINST_KEY}" "EstimatedSize" "$0"

  ; Silent installs bring the tray back without asking. Pingo's own updater (/updater) runs
  ; as SYSTEM, so the service starts the tray in the user's session instead.
  ${GetParameters} $R0
  ClearErrors
  ${GetOptions} $R0 "/updater" $R1
  ${If} ${Silent}
  ${AndIf} ${Errors}
    Exec '"$WINDIR\explorer.exe" "$INSTDIR\pingo-tray.exe"'
  ${EndIf}
SectionEnd

Section "Uninstall"
  SetShellVarContext all
  !insertmacro CloseApps

  ; Stops the tunnel, removes the service and any kill switch filters.
  DetailPrint "Removing the Pingo service..."
  nsExec::ExecToLog '"$INSTDIR\pingo-service.exe" uninstall'
  Pop $0

  DeleteRegValue HKLM "${RUN_KEY}" "Pingo"
  DeleteRegKey HKLM "Software\Classes\pingo"
  Delete "$SMPROGRAMS\Pingo.lnk"
  Delete "$DESKTOP\Pingo.lnk"

  Delete "$INSTDIR\Pingo.exe"
  Delete "$INSTDIR\pingo-service.exe"
  Delete "$INSTDIR\pingo-tray.exe"
  Delete "$INSTDIR\pingoctl.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\Uninstall Pingo.exe"
  RMDir "$INSTDIR"

  ${IfNot} ${Silent}
    MessageBox MB_YESNO|MB_DEFBUTTON2 "Also delete your Pingo servers, subscriptions and settings?" IDNO keepdata
      RMDir /r "$APPDATA\Pingo" ; ProgramData, with the all-users shell context
    keepdata:
  ${EndIf}

  DeleteRegKey HKLM "${UNINST_KEY}"
SectionEnd
