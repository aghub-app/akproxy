Unicode true
# Wails 3.2.0 create:nsis:installer, fixed to a per-user amd64 installation.
!include "wails_tools.nsh"

VIProductVersion "${NUMERIC_VERSION}"
VIFileVersion "${NUMERIC_VERSION}"
VIAddVersionKey "CompanyName" "aghub-app"
VIAddVersionKey "FileDescription" "akproxy Setup"
VIAddVersionKey "ProductVersion" "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion" "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright" "Copyright aghub-app"
VIAddVersionKey "ProductName" "akproxy"

ManifestDPIAware true
!include "MUI2.nsh"
!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Name "akproxy"
OutFile "..\..\bin\akproxy-windows-amd64-setup.exe"
InstallDir "${APP_DIR}"
ShowInstDetails show

Function .onInit
    !insertmacro wails.checkArchitecture
    # Do not allow /D to redirect a later overwrite or removal.
    StrCpy $INSTDIR "${APP_DIR}"
FunctionEnd

Section
    !insertmacro wails.setShellContext
    !insertmacro CheckInstallation
    !insertmacro wails.webview2runtime
    SetOutPath "$INSTDIR"
    !insertmacro wails.files
    ClearErrors
    CreateShortcut "${SHORTCUT}" "$INSTDIR\akproxy.exe"
    !insertmacro wails.writeUninstaller
    ${If} ${Errors}
        !insertmacro Fail "Could not register akproxy. Close the application and run Setup again."
    ${EndIf}
SectionEnd

Section "uninstall"
    !insertmacro wails.setShellContext
    ${If} $INSTDIR != "${APP_DIR}"
        !insertmacro Fail "Run the uninstaller from the installed application folder."
    ${EndIf}
    !insertmacro CheckInstallation
    # The desktop owns the CLI marker, locking and PATH rules.
    ${If} ${FileExists} "$INSTDIR\akproxy.exe"
        ClearErrors
        ExecWait '"$INSTDIR\akproxy.exe" --uninstall-bundled-cli' $0
        ${If} ${Errors}
        ${OrIf} $0 != 0
            !insertmacro Fail "Could not remove the user command. Close the CLI, check file permissions and retry."
        ${EndIf}
    ${EndIf}
    ClearErrors
    Delete "$INSTDIR\akproxy.exe"
    ${If} ${FileExists} "$INSTDIR\akproxy-cli.exe"
        Delete "$INSTDIR\akproxy-cli.exe"
    ${EndIf}
    Delete "${SHORTCUT}"
    ${If} ${Errors}
        !insertmacro Fail "Close akproxy and try uninstalling again."
    ${EndIf}
    !insertmacro wails.deleteUninstaller
    RMDir "$INSTDIR"
SectionEnd
