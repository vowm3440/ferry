; Ferry NSIS Installer Script (LZMA Solid)
; Build with: makensis /DVERSION=1.0.0 /DOUTFILE=..\dist\Ferry-1.0.0-windows-amd64-setup.exe installer.nsi

!include "MUI2.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"

!ifndef VERSION
  !define VERSION "1.0.0-dev"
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

!macro STOP_FERRY_GRACEFULLY PREFIX
  ; 1. Ask running Ferry.exe to restore system proxy and exit cleanly (named labels avoid +N macro drift).
  IfFileExists "$INSTDIR\Ferry.exe" 0 ${PREFIX}_skip_quit
    nsExec::ExecToLog '"$INSTDIR\Ferry.exe" --quit'
    StrCpy $R9 0
    ${PREFIX}_wait_quit:
      nsExec::ExecToStack 'cmd.exe /C tasklist /FI "IMAGENAME eq Ferry.exe" /NH | findstr /I "Ferry.exe"'
      Pop $R8
      Pop $R7
      IntCmp $R8 0 0 ${PREFIX}_gui_done ${PREFIX}_gui_done
      IntCmp $R9 12 ${PREFIX}_skip_quit 0 ${PREFIX}_skip_quit
      Sleep 250
      IntOp $R9 $R9 + 1
      Goto ${PREFIX}_wait_quit
  ${PREFIX}_skip_quit:
  nsExec::ExecToLog 'taskkill.exe /IM Ferry.exe'

  StrCpy $R9 0
  ${PREFIX}_loop_gui:
    nsExec::ExecToStack 'cmd.exe /C tasklist /FI "IMAGENAME eq Ferry.exe" /NH | findstr /I "Ferry.exe"'
    Pop $R8
    Pop $R7
    IntCmp $R8 0 0 ${PREFIX}_gui_done ${PREFIX}_gui_done
    IntCmp $R9 20 ${PREFIX}_gui_force 0 ${PREFIX}_gui_force
    Sleep 250
    IntOp $R9 $R9 + 1
    Goto ${PREFIX}_loop_gui
  ${PREFIX}_gui_force:
    nsExec::ExecToLog 'taskkill.exe /F /IM Ferry.exe'
  ${PREFIX}_gui_done:

  ; 2. Stop FerryCore service and poll until STOPPED (up to 8s).
  nsExec::ExecToLog 'sc.exe stop FerryCore'
  StrCpy $R9 0
  ${PREFIX}_loop_svc:
    nsExec::ExecToStack 'cmd.exe /C sc.exe query FerryCore | findstr /I "STATE"'
    Pop $R8
    Pop $R7
    IntCmp $R8 0 0 ${PREFIX}_svc_done ${PREFIX}_svc_done
    nsExec::ExecToStack 'cmd.exe /C sc.exe query FerryCore | findstr /I "STOPPED"'
    Pop $R8
    Pop $R7
    IntCmp $R8 0 ${PREFIX}_svc_done 0 0
    IntCmp $R9 32 ${PREFIX}_svc_force 0 ${PREFIX}_svc_force
    Sleep 250
    IntOp $R9 $R9 + 1
    Goto ${PREFIX}_loop_svc
  ${PREFIX}_svc_force:
    nsExec::ExecToLog 'taskkill.exe /F /IM ferry-core.exe'
  ${PREFIX}_svc_done:
  Sleep 250
!macroend

Section "Ferry Core & GUI" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"

  ; Gracefully stop running GUI and FerryCore service before replacing binaries.
  !insertmacro STOP_FERRY_GRACEFULLY inst

  File "${BINDIR}\Ferry.exe"
  File "${BINDIR}\ferry-core.exe"
  File "..\LICENSE"
  File "..\NOTICE"
  File "..\README.md"

  ; Keep existing FerryCore service synced with upgraded binaries and GUI SHA-256.
  nsExec::ExecToLog '"$INSTDIR\ferry-core.exe" refresh-installed-service'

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
  ; Gracefully stop tray Ferry.exe (restoring system proxy) and FerryCore service first.
  !insertmacro STOP_FERRY_GRACEFULLY uninst

  ; Stop and remove service + ProgramData auth & cache artifacts via ferry-core
  IfFileExists "$INSTDIR\ferry-core.exe" 0 uninst_skip_uninstall_svc
    nsExec::ExecToLog '"$INSTDIR\ferry-core.exe" uninstall-service'
  uninst_skip_uninstall_svc:
  nsExec::ExecToLog 'sc.exe stop FerryCore'
  nsExec::ExecToLog 'sc.exe delete FerryCore'
  SetShellVarContext all
  Delete "$APPDATA\Ferry\cache.db"
  RMDir /r "$APPDATA\Ferry\service"
  RMDir /r "$APPDATA\Ferry\service-client"
  RMDir /r "$APPDATA\Ferry\rulesets"
  RMDir "$APPDATA\Ferry"

  Delete "$SMPROGRAMS\Ferry\Ferry.lnk"
  Delete "$SMPROGRAMS\Ferry\Uninstall Ferry.lnk"
  RMDir "$SMPROGRAMS\Ferry"

  Delete "$INSTDIR\Ferry.exe"
  Delete "$INSTDIR\ferry-core.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\NOTICE"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"

  ; Clean up autostart and both HKLM + HKCU deep-link registrations.
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "Ferry"
  DeleteRegKey HKLM "Software\Classes\ferry"
  DeleteRegKey HKCU "Software\Classes\ferry"
  DeleteRegKey HKLM "Software\Ferry"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\Ferry"
SectionEnd
