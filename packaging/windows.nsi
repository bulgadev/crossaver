; The Windows installer. Per user: no administrator prompt, installed in
; %LOCALAPPDATA%\Programs\crossaver, with a Start menu entry for the tray.
; Built by windows.sh, which puts this file next to the files it installs.

Unicode true
!include "MUI2.nsh"

!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\crossaver"

Name "crossaver"
OutFile "${OUTFILE}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\crossaver"
SetCompressor /SOLID lzma
BrandingText " "

VIProductVersion "${NUMVERSION}"
VIAddVersionKey "ProductName" "crossaver"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "crossaver installer"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "Apache-2.0"

!define MUI_ICON "crossaver.ico"
!define MUI_UNICON "crossaver.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\crossaver-tray.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Start crossaver"
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section
  ; A running tray keeps its program file open, so it's stopped first.
  ; It writes saves atomically, so stopping it mid-sync loses nothing.
  nsExec::Exec 'taskkill /F /IM crossaver-tray.exe'
  Sleep 500

  SetOutPath "$INSTDIR"
  File "crossaver.exe"
  File "crossaver-tray.exe"
  File "crossaver.ico"
  File "LICENSE.txt"
  File "NOTICE.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateShortcut "$SMPROGRAMS\crossaver.lnk" "$INSTDIR\crossaver-tray.exe" "" "$INSTDIR\crossaver.ico"

  WriteRegStr HKCU "${UNINST}" "DisplayName" "crossaver"
  WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST}" "Publisher" "crossaver"
  WriteRegStr HKCU "${UNINST}" "URLInfoAbout" "https://github.com/bulgadev/crossaver"
  WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\crossaver.ico"
  WriteRegStr HKCU "${UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
SectionEnd

; The config (%APPDATA%\crossaver) stays, so reinstalling keeps the link
; to the server. Unlink the device in the panel to end it.
Section "Uninstall"
  nsExec::Exec 'taskkill /F /IM crossaver-tray.exe'
  nsExec::Exec '"$INSTDIR\crossaver.exe" autostart off'
  Sleep 500
  Delete "$INSTDIR\crossaver.exe"
  Delete "$INSTDIR\crossaver-tray.exe"
  Delete "$INSTDIR\crossaver.ico"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\NOTICE.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\crossaver.lnk"
  DeleteRegKey HKCU "${UNINST}"
SectionEnd
