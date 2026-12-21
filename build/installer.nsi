; Ferry NSIS Installer Script (LZMA Solid)
; Build with: makensis /DVERSION=1.2.0 /DOUTFILE=..\dist\Ferry-1.2.0-windows-amd64-setup.exe installer.nsi

!include "MUI2.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"

!ifndef VERSION
  !define VERSION "1.2.0"
!endif
!ifndef BINDIR
  !define BINDIR "..\bin"
!endif
!ifndef OUTFILE
  !define OUTFILE "..\dist\Ferry-${VERSION}-windows-amd64-setup.exe"
!endif

Name "Ferry ${VERSION}"
OutFile "${OUTFILE}"
Unicode True
SetCompressor /SOLID lzma
SetCompressorDictSize 32
InstallDir "$PROGRAMFILES64\Ferry"
InstallDirRegKey HKLM "Software\Ferry" "InstallDir"
RequestExecutionLevel admin

!define MUI_ABORTWARNING
!define MUI_ICON "ferry.ico"
!define MUI_UNICON "ferry.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\Ferry.exe"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "..\LICENSE"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

Section "Ferry Core & GUI" SecMain
  SectionIn RO
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${BINDIR}\Ferry.exe"
  File "${BINDIR}\ferry-core.exe"
  File /nonfatal "${BINDIR}\oh-my-hysteria.exe"

  ; The packaged helper stages both program images and any installed service
  ; before asking the GUI to exit. Only it owns the service and rollback.
  nsExec::ExecToLog '"$PLUGINSDIR\ferry-core.exe" refresh-installed-service --install-dir "$INSTDIR\."'
  Pop $0
  StrCmp $0 "0" inst_committed
  SetErrorLevel 1
  StrCmp $0 "1" inst_failed
    SetErrorLevel 3
    DetailPrint "Ferry could not confirm the update. Any recovery files have been retained."
  inst_failed:
    Abort "Ferry update did not complete. See the installation details."
  inst_committed:
  SetOutPath "$INSTDIR"
  File "..\LICENSE"
  File "..\NOTICE"
  File "..\README.md"

  SetOutPath "$INSTDIR\rulesets"
  File "${BINDIR}\rulesets\*.srs"

  WriteRegStr HKLM "Software\Ferry" "InstallDir" "$INSTDIR"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "DisplayName" "Ferry"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "Publisher" "Ferry Project"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "DisplayIcon" '"$INSTDIR\Ferry.exe"'
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "NoModify" 1
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry" "NoRepair" 1

  ; Register ferry:// deep-link protocol handler explicitly in HKLM\Software\Classes
  WriteRegStr HKLM "Software\Classes\ferry" "" "URL:Ferry Protocol"
  WriteRegStr HKLM "Software\Classes\ferry" "URL Protocol" ""
  WriteRegStr HKLM "Software\Classes\ferry\DefaultIcon" "" '"$INSTDIR\Ferry.exe",0'
  WriteRegStr HKLM "Software\Classes\ferry\shell\open\command" "" '"$INSTDIR\Ferry.exe" "%1"'

  CreateDirectory "$SMPROGRAMS\Ferry"
  CreateShortcut "$SMPROGRAMS\Ferry\Ferry.lnk" "$INSTDIR\Ferry.exe"
  CreateShortcut "$SMPROGRAMS\Ferry\Uninstall Ferry.lnk" "$INSTDIR\Uninstall.exe"

  WriteUninstaller "$INSTDIR\Uninstall.exe"
SectionEnd

Function .onInstSuccess
  ; In-app silent updates pass /S /LAUNCH: relaunch Ferry via explorer.exe at normal user privilege.
  ${GetParameters} $R0
  ClearErrors
  ${GetOptions} $R0 "/LAUNCH" $R1
  IfErrors done_launch
    Exec '"$WINDIR\explorer.exe" "$INSTDIR\Ferry.exe"'
  done_launch:
FunctionEnd

Section "Uninstall"
  ; Older helpers reject maintain-service before changing any machine state.
  nsExec::ExecToLog '"$INSTDIR\ferry-core.exe" maintain-service uninstall-service --package'
  Pop $0
  StrCmp $0 "0" uninst_committed
  SetErrorLevel 1
  StrCmp $0 "1" uninst_failed
    SetErrorLevel 3
    DetailPrint "Ferry could not confirm service removal. The installation has been retained."
  uninst_failed:
    Abort "Ferry removal did not complete. See the installation details."
  uninst_committed:
  SetShellVarContext all

  Delete "$SMPROGRAMS\Ferry\Ferry.lnk"
  Delete "$SMPROGRAMS\Ferry\Uninstall Ferry.lnk"
  RMDir "$SMPROGRAMS\Ferry"

  Delete "$INSTDIR\Ferry.exe"
  Delete "$INSTDIR\ferry-core.exe"
  Delete "$INSTDIR\oh-my-hysteria.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\NOTICE"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\Uninstall.exe"
  Delete "$INSTDIR\rulesets\*.srs"
  RMDir "$INSTDIR\rulesets"
  RMDir "$INSTDIR"

  ; Clean up autostart and both HKLM + HKCU deep-link registrations.
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "Ferry"
  DeleteRegKey HKLM "Software\Classes\ferry"
  DeleteRegKey HKCU "Software\Classes\ferry"
  DeleteRegKey HKLM "Software\Ferry"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry"
SectionEnd
