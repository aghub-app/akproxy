# Adapted from the Wails v3.2.0 user-scope NSIS template.
!include "x64.nsh"
!include "WinVer.nsh"
!include "LogicLib.nsh"
!include "Win\COM.nsh"

!if "${WAILS_INSTALL_SCOPE}" != "user"
    !error "Only per-user installation is supported"
!endif
RequestExecutionLevel user
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\aghub-app.akproxy"
!define APP_DIR "$LOCALAPPDATA\Programs\akproxy"
!define SHORTCUT "$SMPROGRAMS\akproxy.lnk"
!define WEBVIEW_KEY "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!macro Fail MESSAGE
    MessageBox MB_OK|MB_ICONSTOP "${MESSAGE}" /SD IDOK
    SetErrorLevel 1
    Abort
!macroend

!macro wails.checkArchitecture
    ${IfNot} ${AtLeastWin10}
    ${OrIfNot} ${IsNativeAMD64}
        !insertmacro Fail "akproxy requires Windows 10 or later on x64."
    ${EndIf}
!macroend

!macro wails.setShellContext
    SetShellVarContext current
    SetRegView 64
!macroend

# Check all files before changing any. OPEN_EXISTING with GENERIC_WRITE
# fails on a running image without truncating or renaming it.
!macro CheckFile NAME
    ${If} ${FileExists} "$INSTDIR\${NAME}"
        StrCpy $1 "$INSTDIR\${NAME}"
        System::Call 'version::GetFileVersionInfoSizeW(w r1, p 0) i.r2'
        ${If} $2 == 0
            !insertmacro Fail "Unrecognized ${NAME} in the akproxy installation folder."
        ${EndIf}
        System::Alloc $2
        Pop $3
        System::Call 'version::GetFileVersionInfoW(w r1, i 0, i r2, p r3) i.r4'
        ${If} $4 != 0
            System::Call 'version::VerQueryValueW(p r3, w "\StringFileInfo\040904b0\ProductName", *p .r5, *i .r6) i.r4'
        ${EndIf}
        StrCpy $7 ""
        ${If} $4 != 0
        ${AndIf} $6 == 8
            # VerQueryValueW counts the terminating null in "akproxy".
            System::Call '*$5(&w8 .r7)'
        ${EndIf}
        System::Free $3
        ${If} $7 != "akproxy"
            !insertmacro Fail "A different program occupies the akproxy installation folder."
        ${EndIf}
        # The desktop or NSIS launcher may still be releasing its image.
        # Retry only the non-mutating probe, never a partially run uninstall.
        StrCpy $8 10
        ${Do}
            System::Call 'kernel32::CreateFileW(w r1, i 0x40000000, i 0, p 0, i 3, i 0, p 0) p.r2'
            ${If} $2 != -1
                ${ExitDo}
            ${EndIf}
            ${If} $8 == 0
                !insertmacro Fail "Quit akproxy from the system tray and close the CLI, then try again."
            ${EndIf}
            IntOp $8 $8 - 1
            Sleep 100
        ${Loop}
        System::Call 'kernel32::CloseHandle(p r2)'
    ${EndIf}
!macroend

# A user may have replaced the original Start menu entry since installation.
!macro CheckShortcut
    ${If} ${FileExists} "${SHORTCUT}"
        StrCpy $3 ""
        !insertmacro ComHlpr_CreateInProcInstance ${CLSID_ShellLink} ${IID_IShellLink} r0 ""
        ${If} $0 P<> 0
            ${IUnknown::QueryInterface} $0 '("${IID_IPersistFile}",.r1)'
            ${If} $1 P<> 0
                ${IPersistFile::Load} $1 '("${SHORTCUT}",0).r2'
                ${If} $2 = 0
                    ${IShellLink::GetPath} $0 '(.r3,${NSIS_MAX_STRLEN},0,0)'
                ${EndIf}
                ${IUnknown::Release} $1 ""
            ${EndIf}
            ${IUnknown::Release} $0 ""
        ${EndIf}
        ${If} $3 != "$INSTDIR\akproxy.exe"
            !insertmacro Fail "A different Start menu shortcut occupies akproxy.lnk. Move it and try again."
        ${EndIf}
    ${EndIf}
!macroend

!macro CheckInstallation
    ReadRegStr $0 HKCU "${UNINST_KEY}" "InstallLocation"
    ${If} $0 == "$INSTDIR"
        !insertmacro CheckFile "akproxy.exe"
        !insertmacro CheckFile "akproxy-cli.exe"
        !insertmacro CheckFile "uninstall.exe"
        !insertmacro CheckShortcut
    ${ElseIf} $0 != ""
    ${OrIf} ${FileExists} "$INSTDIR\akproxy.exe"
    ${OrIf} ${FileExists} "$INSTDIR\akproxy-cli.exe"
    ${OrIf} ${FileExists} "$INSTDIR\uninstall.exe"
    ${OrIf} ${FileExists} "${SHORTCUT}"
        !insertmacro Fail "An existing file or shortcut conflicts with akproxy. Move it and try again."
    ${EndIf}
!macroend

!macro wails.files
    File "/oname=akproxy.exe" "${ARG_WAILS_AMD64_BINARY}"
    File "/oname=akproxy-cli.exe" "..\..\bin\akproxy-cli.exe"
!macroend

!macro wails.writeUninstaller
    WriteUninstaller "$INSTDIR\uninstall.exe"
    WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "aghub-app"
    WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "akproxy"
    WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${INFO_PRODUCTVERSION}"
    WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\akproxy.exe"
    WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
    WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '$\"$INSTDIR\uninstall.exe$\"'
    WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '$\"$INSTDIR\uninstall.exe$\" /S'
    WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
    WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
!macroend

!macro wails.deleteUninstaller
    Delete "$INSTDIR\uninstall.exe"
    DeleteRegKey HKCU "${UNINST_KEY}"
!macroend

!macro ReadWebViewVersion
    ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${WEBVIEW_KEY}" "pv"
    ${If} $0 == ""
    ${OrIf} $0 == "0.0.0.0"
        ReadRegStr $0 HKCU "Software\${WEBVIEW_KEY}" "pv"
    ${EndIf}
!macroend

!macro wails.webview2runtime
    !insertmacro ReadWebViewVersion
    ${If} $0 == ""
    ${OrIf} $0 == "0.0.0.0"
        DetailPrint "Installing Microsoft Edge WebView2 Runtime..."
        InitPluginsDir
        SetOutPath "$PLUGINSDIR"
        File "..\..\bin\MicrosoftEdgeWebview2Setup.exe"
        ExecWait '"$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install' $1
        !insertmacro ReadWebViewVersion
        ${If} $0 == ""
        ${OrIf} $0 == "0.0.0.0"
            !insertmacro Fail "Install Microsoft Edge WebView2 Runtime with an internet connection and try again."
        ${EndIf}
    ${EndIf}
!macroend
