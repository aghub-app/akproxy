# Only the disposable hosted Windows runner may install into its user profile.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:AK_INSTALL_TEST -ne 'github-hosted') { throw 'Hosted CI only' }
$dir = "$env:LOCALAPPDATA\Programs\akproxy"
$reg = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\aghub-app.akproxy'
$link = Join-Path ([Environment]::GetFolderPath('Programs')) 'akproxy.lnk'
$exe = "$dir\akproxy.exe"
$cli = "$dir\akproxy-cli.exe"
$userCLI = "$env:USERPROFILE\.local\bin\akproxy.exe"
$marker = "$env:USERPROFILE\.local\bin\.akproxy-cli"
function Read-UserPath {
    # Compare entries, ignoring empty fields such as a trailing semicolon.
    return (((Get-ItemProperty HKCU:\Environment).Path -split ';') | Where-Object { $_ }) -join ';'
}
$pathBefore = Read-UserPath
$setup = 'build\bin\akproxy-windows-amd64-setup.exe'
$profileRoot = Join-Path $env:RUNNER_TEMP 'akproxy test profile'
$env:AKPROXY_CONFIG_DIR = $profileRoot
$env:AKPROXY_PORT = '18317'
foreach ($item in @($dir, $reg, $link, $userCLI, $marker, $profileRoot)) {
    if (Test-Path $item) { throw "Unexpected existing installation at $item" }
}

function Run-Installer([string]$Path, [string]$Arguments, [bool]$ExpectFailure = $false) {
    $process = Start-Process -FilePath $Path -ArgumentList $Arguments -Wait -PassThru
    if (($process.ExitCode -ne 0) -ne $ExpectFailure) { throw "$Path returned $($process.ExitCode)" }
}

function Test-Installation([string]$Version) {
    $info = Get-ItemProperty $reg
    if ($info.DisplayVersion -ne $Version -or $info.InstallLocation -ne $dir -or
        $info.UninstallString -ne ('"' + $dir + '\uninstall.exe"')) { throw 'Invalid uninstall registration' }
    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut($link)
    if ($shortcut.TargetPath -ne $exe) { throw 'Incorrect Start menu target' }
    if ((Get-Item $exe).VersionInfo.ProductVersion -ne $Version -or
        (Get-Item $cli).VersionInfo.ProductVersion -ne $Version -or
        (& $cli --version) -ne $Version) { throw 'Wrong desktop or CLI version' }
    Run-Installer $exe '--check-plugin-engine'
    $app = Start-Process -FilePath $shortcut.TargetPath -PassThru
    try {
        $deadline = [datetime]::UtcNow.AddSeconds(60)
        do {
            if ($app.HasExited) { throw "Desktop exited early ($($app.ExitCode))" }
            Start-Sleep -Milliseconds 500
            $status = & $cli status --json 2>$null
            $app.Refresh()
            if ($LASTEXITCODE -eq 0 -and $app.MainWindowHandle -ne 0) { break }
        } while ([datetime]::UtcNow -lt $deadline)
        if (!$status -or ($status | ConvertFrom-Json).version -ne $Version -or $app.MainWindowHandle -eq 0) {
            throw 'Missing native window or IPC version'
        }
        if ((& $userCLI --version) -ne $Version -or !(Test-Path $marker)) { throw 'Per-user CLI not installed' }
        if ((Get-ItemProperty HKCU:\Environment).Path.Split(';') -notcontains (Split-Path $userCLI)) {
            throw 'User PATH missing'
        }
        if ($Version -like '*-rc.*') {
            Run-Installer $setup '/S' $true
            if ((Get-ItemProperty $reg).DisplayVersion -ne $Version) { throw 'Replaced running app' }
        }
        Write-Host "$Version verified Start menu, window, IPC, command, engine and HKCU"
    } finally {
        if (!$app.HasExited) { $app.Kill($true); $app.WaitForExit() }
    }
}

New-Item -ItemType Directory -Path $dir | Out-Null
Set-Content $exe 'unrelated'
Run-Installer 'build\rc\akproxy-windows-amd64-setup.exe' '/S' $true
if ((Get-Content $exe) -ne 'unrelated') { throw 'Setup overwrote an unrelated program' }
Remove-Item $exe
Run-Installer 'build\rc\akproxy-windows-amd64-setup.exe' '/S'
Test-Installation '1.0.5-rc.1'
# An old uninstall registration must not authorize overwriting foreign files.
foreach ($item in @($link, "$dir\uninstall.exe")) {
    Move-Item $item "$item.saved"
    if ($item -eq $link) {
        $foreign = (New-Object -ComObject WScript.Shell).CreateShortcut($link)
        $foreign.TargetPath = "$env:WINDIR\System32\notepad.exe"
        $foreign.Save()
    } else {
        Copy-Item "$env:WINDIR\System32\notepad.exe" $item
    }
    $digest = (Get-FileHash $item).Hash
    Run-Installer $setup '/S' $true
    if ((Get-FileHash $item).Hash -ne $digest -or (& $cli --version) -ne '1.0.5-rc.1') {
        throw "Setup modified a conflicting installation at $item"
    }
    Remove-Item $item
    Move-Item "$item.saved" $item
}
Write-Host 'Preserved replaced Start menu shortcut and foreign uninstaller'
$sentinels = @("$dir\keep.txt", "$profileRoot\auths\keep.txt", "$profileRoot\plugins\keep.txt")
foreach ($path in $sentinels) {
    New-Item -ItemType Directory -Force -Path (Split-Path $path) | Out-Null
    Set-Content $path 'preserve'
}
$config = "$profileRoot\config.yaml"
$before = (Get-FileHash $config).Hash
if ((Get-Item $setup).VersionInfo.ProductVersion -ne '1.0.5') { throw 'Setup version resource missing' }
Run-Installer $setup '/S'
Test-Installation '1.0.5'
foreach ($name in @('akproxy.exe','akproxy-cli.exe')) {
    if ((Get-FileHash "$dir\$name").Hash -ne (Get-FileHash "build\bin\$name").Hash) { throw "Changed $name" }
}
Run-Installer "$dir\uninstall.exe" '/S'
foreach ($item in @($reg, $link, $exe, $cli, $marker, $userCLI, "$dir\uninstall.exe")) {
    if (Test-Path $item) { throw "Uninstall left $item" }
}
foreach ($path in $sentinels) {
    if ((Get-Content $path) -ne 'preserve') { throw 'User file was modified' }
}
if ((Get-FileHash $config).Hash -ne $before) { throw 'Config changed' }
if ((Read-UserPath) -ne $pathBefore) { throw 'User PATH was not restored' }
Write-Host 'RC to stable upgrade, running-app refusal, cleanup and user data preservation passed'
