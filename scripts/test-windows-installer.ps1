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
$rc = 'build\rc\akproxy-windows-amd64-setup.exe'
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

function Run-Uninstaller([bool]$ExpectFailure = $false) {
    # NSIS normally spawns a temporary copy and exits before that copy.
    # Use the documented _?= form on our own copy to observe its real exit code.
    $worker = Join-Path $env:RUNNER_TEMP 'akproxy-uninstall-test.exe'
    Copy-Item "$dir\uninstall.exe" $worker
    try {
        Run-Installer $worker "/S _?=$dir" $ExpectFailure
    } finally {
        Remove-Item $worker
    }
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

function Assert-Backups {
    foreach ($name in $backups.Keys) {
        if ((Get-FileHash $name).Hash -ne $backups[$name]) { throw "Changed user backup $name" }
    }
}

function Assert-Removed {
    foreach ($item in @($reg, $link, $exe, $cli, $marker, $userCLI, "$dir\uninstall.exe", $pathMarker)) {
        if (Test-Path $item) { throw "Uninstall left $item" }
    }
    if ((Read-UserPath) -ne $pathBefore) { throw 'User PATH was not restored' }
    Assert-Backups
}

$bin = Split-Path $userCLI
$pathMarker = "$bin\.akproxy-path-added"
$backups = @{}
New-Item -ItemType Directory -Force -Path $bin | Out-Null
foreach ($name in @("$userCLI.old", "$userCLI.old-23-0")) {
    if (Test-Path $name) { throw "Unexpected existing backup $name" }
    Set-Content $name 'user backup'
    $backups[$name] = (Get-FileHash $name).Hash
}

New-Item -ItemType Directory -Path $dir | Out-Null
Set-Content $exe 'unrelated'
Run-Installer $rc '/S' $true
if ((Get-Content $exe) -ne 'unrelated') { throw 'Setup overwrote an unrelated program' }
Remove-Item $exe
Run-Installer $rc '/S'
Test-Installation '1.0.5-rc.1'
Assert-Backups
# Even an exact user copy of a managed binary is not our rollback file.
$copy = "$userCLI.old-42-1"
if (Test-Path $copy) { throw "Unexpected existing backup $copy" }
Copy-Item $userCLI $copy
$backups[$copy] = (Get-FileHash $copy).Hash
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
Assert-Backups
foreach ($name in @('akproxy.exe','akproxy-cli.exe')) {
    if ((Get-FileHash "$dir\$name").Hash -ne (Get-FileHash "build\bin\$name").Hash) { throw "Changed $name" }
}
Run-Installer "$dir\uninstall.exe" '/S'
Assert-Removed
foreach ($path in $sentinels) {
    if ((Get-Content $path) -ne 'preserve') { throw 'User file was modified' }
}
if ((Get-FileHash $config).Hash -ne $before) { throw 'Config changed' }
Write-Host 'RC to stable upgrade, running-app refusal, cleanup and user data preservation passed'
Write-Host 'First launch, upgrade and uninstall preserved user .old, numbered backup and copied CLI'

# No launch between the new Setup and uninstall: PATH still points at A.
Run-Installer $rc '/S'
Test-Installation '1.0.5-rc.1'
Run-Installer $setup '/S'
if ((& $cli --version) -ne '1.0.5' -or (& $userCLI --version) -ne '1.0.5-rc.1') {
    throw 'Expected B in the install folder and A in the user PATH'
}
Run-Installer "$dir\uninstall.exe" '/S'
Assert-Removed
Write-Host 'Upgrade without launching B removed A, marker and added PATH'

# A real sharing violation must stop uninstall even when the bundle is damaged.
Run-Installer $setup '/S'
Test-Installation '1.0.5'
Remove-Item $cli
$held = [IO.File]::Open($userCLI, 'Open', 'Read', 'Read')
try {
    Run-Uninstaller $true
    foreach ($item in @($reg, $exe, $userCLI, $marker, "$dir\uninstall.exe")) {
        if (!(Test-Path $item)) { throw "Uninstall ignored a locked user command and removed $item" }
    }
} finally { $held.Dispose() }
Run-Uninstaller
Assert-Removed
Write-Host 'Missing bundled CLI: blocked locked removal, then uninstalled cleanly after unlock'

# Exercise an existing PATH entry independently of akproxy's PATH marker.
$original = (Get-ItemProperty HKCU:\Environment).Path
try {
    if ($original.Split(';') -notcontains $bin) {
        Set-ItemProperty HKCU:\Environment -Name Path -Value "$bin;$original"
    }
    $pathBefore = Read-UserPath
    Run-Installer $setup '/S'
    Test-Installation '1.0.5'
    Run-Uninstaller
    Assert-Removed
    Write-Host 'Uninstall preserved a pre-existing PATH entry'

    Run-Installer $setup '/S'
    Test-Installation '1.0.5'
    Set-Content $userCLI 'replacement'
    $replacement = (Get-FileHash $userCLI).Hash
    Remove-Item $cli
    Run-Uninstaller
    if ((Test-Path $reg) -or (Test-Path $exe) -or (Test-Path "$dir\uninstall.exe") -or
        (Get-FileHash $userCLI).Hash -ne $replacement -or (Read-UserPath) -ne $pathBefore) {
        throw 'Damaged install did not uninstall safely alongside an unrelated command'
    }
    Assert-Backups
    Write-Host 'Missing bundled CLI: removed application and preserved user replacement'
} finally {
    Set-ItemProperty HKCU:\Environment -Name Path -Value $original
}
