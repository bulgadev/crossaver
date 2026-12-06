; The Windows installer. Per user: no administrator prompt, installed in
; %LOCALAPPDATA%\Programs\transaver, with a Start menu entry for the tray.
; Built by windows.sh, which puts this file next to the files it installs.

Unicode true
!include "MUI2.nsh"

!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\transaver"

Name "transaver"
OutFile "${OUTFILE}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\transaver"
SetCompressor /SOLID lzma
BrandingText " "

VIProductVersion "${NUMVERSION}"
VIAddVersionKey "ProductName" "transaver"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "transaver installer"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "Apache-2.0"

!define MUI_ICON "transaver.ico"
!define MUI_UNICON "transaver.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\transaver-tray.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Start transaver"
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section
  ; A running tray keeps its program file open, so it's stopped first.
  ; It writes saves atomically, so stopping it mid-sync loses nothing.
  nsExec::Exec 'taskkill /F /IM transaver-tray.exe'
  Sleep 500

  SetOutPath "$INSTDIR"
  File "transaver.exe"
  File "transaver-tray.exe"
  File "transaver.ico"
  File "LICENSE.txt"
  File "NOTICE.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateShortcut "$SMPROGRAMS\transaver.lnk" "$INSTDIR\transaver-tray.exe" "" "$INSTDIR\transaver.ico"

  WriteRegStr HKCU "${UNINST}" "DisplayName" "transaver"
  WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST}" "Publisher" "transaver"
  WriteRegStr HKCU "${UNINST}" "URLInfoAbout" "https://github.com/bulgadev/transaver"
  WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\transaver.ico"
  WriteRegStr HKCU "${UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
SectionEnd

; The config (%APPDATA%\transaver) stays, so reinstalling keeps the link
; to the server. Unlink the device in the panel to end it.
Section "Uninstall"
  nsExec::Exec 'taskkill /F /IM transaver-tray.exe'
  nsExec::Exec '"$INSTDIR\transaver.exe" autostart off'
  Sleep 500
  Delete "$INSTDIR\transaver.exe"
  Delete "$INSTDIR\transaver-tray.exe"
  Delete "$INSTDIR\transaver.ico"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\NOTICE.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\transaver.lnk"
  DeleteRegKey HKCU "${UNINST}"
SectionEnd
