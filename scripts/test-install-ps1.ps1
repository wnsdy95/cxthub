# Tests distrib/install.ps1 on Windows without the network: each case runs
# the script as a person does (its text piped to Invoke-Expression, in a
# PowerShell of its own) against a fake release in a folder
# (CXT_ASSET_DIR). The programs in the fake releases are stand-ins built
# with Go: `version` prints "cxt <version>", `sleep N` runs for N seconds.
#
#   pwsh -File scripts/test-install-ps1.ps1 [-Shells powershell,pwsh]
#
# Each case runs once in each shell given (default: Windows PowerShell 5.1,
# and PowerShell 7 when it is installed). Needs Windows and Go. It adds
# folders to the user's PATH (HKCU\Environment) as the install script does,
# and puts the value back as it was at the end: run it on a CI runner or a
# computer you do not mind that on. The release-windows-snapshot job of
# .github/workflows/ci.yml runs it.
param(
    [string[]] $Shells = @()
)
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$installScript = Join-Path $root 'distrib\install.ps1'
$T = Join-Path ([IO.Path]::GetTempPath()) ('cxt-test-install-ps1-' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Path $T | Out-Null
if ($Shells.Count -eq 0) {
    $Shells = @('powershell')
    if (Get-Command pwsh -ErrorAction SilentlyContinue) { $Shells += 'pwsh' }
}
$script:failures = 0
function Pass([string] $Name) { Write-Output "ok   $Name" }
function Fail([string] $Name, [string] $Detail) {
    Write-Output "FAIL $Name"
    if ($Detail) { ($Detail -split "`n") | ForEach-Object { Write-Output "     | $_" } }
    $script:failures++
}
function Check([string] $Name, [bool] $Ok, [string] $Detail) {
    if ($Ok) { Pass $Name } else { Fail $Name $Detail }
}
function Sha256([string] $Path) { (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant() }

# --- stand-ins -------------------------------------------------------------
$standinSource = Join-Path $T 'standin'
New-Item -ItemType Directory -Path $standinSource | Out-Null
Set-Content -LiteralPath (Join-Path $standinSource 'go.mod') -Value "module standin`n`ngo 1.22`n" -NoNewline
Set-Content -LiteralPath (Join-Path $standinSource 'main.go') -NoNewline -Value @'
// A stand-in for cxt.exe in the tests of distrib/install.ps1.
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("cxt", version)
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "sleep" {
		seconds, _ := strconv.Atoi(os.Args[2])
		time.Sleep(time.Duration(seconds) * time.Second)
		return
	}
	os.Exit(2)
}
'@
# standin VERSION: a cxt.exe that prints "cxt VERSION".
function Standin([string] $Version) {
    $out = Join-Path $T "bin\$Version\cxt.exe"
    if (-not (Test-Path -LiteralPath $out)) {
        Push-Location $standinSource
        try {
            $env:CGO_ENABLED = '0'
            & go build -o $out "-ldflags=-X main.version=$Version" .
            if ($LASTEXITCODE -ne 0) { throw "go build of the stand-in $Version failed" }
        } finally {
            Pop-Location
        }
    }
    return $out
}

Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
# Release PROGRAM [-Entries NAMES] [-Arm]: a fake release folder with
# cxt_windows_amd64.zip (and cxt_windows_arm64.zip with -Arm) holding
# PROGRAM as cxt.exe and the three other files, or the entries NAMES, and
# checksums.txt. Returns the folder.
function Release([string] $Program, [string[]] $Entries = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'), [switch] $Arm) {
    $dir = Join-Path $T ("release\" + [Guid]::NewGuid().ToString('N').Substring(0, 8))
    New-Item -ItemType Directory -Path $dir | Out-Null
    $arches = @('amd64')
    if ($Arm) { $arches += 'arm64' }
    $sums = @()
    foreach ($arch in $arches) {
        $name = "cxt_windows_$arch.zip"
        $zip = [IO.Compression.ZipFile]::Open((Join-Path $dir $name), [IO.Compression.ZipArchiveMode]::Create)
        try {
            foreach ($entry in $Entries) {
                if ($entry -ieq 'cxt.exe') {
                    [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $Program, $entry)
                } elseif ($entry.EndsWith('/')) {
                    [void]$zip.CreateEntry($entry)
                } else {
                    $writer = New-Object IO.StreamWriter($zip.CreateEntry($entry).Open())
                    try { $writer.Write("the $entry of the test release`n") } finally { $writer.Dispose() }
                }
            }
        } finally {
            $zip.Dispose()
        }
        $sums += "$(Sha256 (Join-Path $dir $name))  $name"
    }
    [IO.File]::WriteAllText((Join-Path $dir 'checksums.txt'), (($sums -join "`n") + "`n"))
    return $dir
}

# --- running the install script -------------------------------------------
# The architecture of this Windows, as install.ps1 reads it.
$windowsArch = (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment' -Name PROCESSOR_ARCHITECTURE).PROCESSOR_ARCHITECTURE
$archOf = @{ AMD64 = 'amd64'; ARM64 = 'arm64' }
$elevated = (New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$environmentKey = 'HKCU:\Environment'
$savedPath = (Get-Item -LiteralPath $environmentKey).GetValue('Path', $null, 'DoNotExpandEnvironmentNames')
$savedKind = $null
if ($null -ne $savedPath) { $savedKind = (Get-Item -LiteralPath $environmentKey).GetValueKind('Path') }

# Install SHELL ENV: runs the install script in SHELL with the variables in
# the hashtable ENV (CXT_* of this process are cleared first). Sets
# $script:out and $script:status.
function Install([string] $Shell, [hashtable] $Environment) {
    $names = @('CXT_VERSION', 'CXT_SHA256', 'CXT_INSTALL_DIR', 'CXT_REPO', 'CXT_ASSET_DIR')
    $saved = @{}
    foreach ($name in $names) { $saved[$name] = [Environment]::GetEnvironmentVariable($name) }
    try {
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $null) }
        foreach ($name in $Environment.Keys) { [Environment]::SetEnvironmentVariable($name, [string]$Environment[$name]) }
        # As a person runs it; a failure's message is printed on one line,
        # as PowerShell may wrap the error it shows.
        $command = "try { Get-Content -Raw -LiteralPath '$installScript' | Invoke-Expression } catch { [Console]::Out.WriteLine('ERROR: ' + `$_.Exception.Message); exit 1 }"
        $previous = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            $script:out = (& $Shell -NoProfile -NonInteractive -Command $command 2>&1 | Out-String)
            $script:status = $LASTEXITCODE
        } finally {
            $ErrorActionPreference = $previous
        }
    } finally {
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    }
}
function NewDir([string] $Name) {
    $dir = Join-Path $T "dirs\$Name"
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    return $dir
}
function Printed([string] $Program) {
    if (-not (Test-Path -LiteralPath $Program)) { return '(no program)' }
    try { return (& $Program version | Out-String).Trim() } catch { return "(does not start: $($_.Exception.Message))" }
}
function Leftovers([string] $Dir) { @(Get-ChildItem -LiteralPath $Dir -Force -File | Where-Object { $_.Name -like '.cxt-*' }) }

try {
    $v1 = Standin '0.9.1'
    $v2 = Standin '0.9.2'
    $wrong = Standin '0.9.9'
    $r1 = Release $v1
    $r2 = Release $v2 -Arm
    $rWrong = Release $wrong

    foreach ($shell in $Shells) {
        $s = "[$shell]"

        # A fresh install, then an update over it.
        $dir = NewDir "$shell-fresh"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        Check "$s installs into CXT_INSTALL_DIR" ($status -eq 0 -and (Test-Path -LiteralPath "$dir\cxt.exe")) $out
        Check "$s the installed program is the release's" ((Test-Path -LiteralPath "$dir\cxt.exe") -and (Sha256 "$dir\cxt.exe") -eq (Sha256 $v1)) $out
        Check "$s says the next step" ($out -match 'Next step: from a code repository, run cxt setup') $out
        $environment = Get-Item -LiteralPath $environmentKey
        $userPath = [string]$environment.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        Check "$s puts the folder on the user's PATH" (@($userPath -split ';' | Where-Object { $_ -ieq $dir }).Count -eq 1) $userPath
        $wantKind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($null -ne $savedKind) { $wantKind = $savedKind }
        Check "$s keeps the kind of the user's PATH ($wantKind)" ($environment.GetValueKind('Path') -eq $wantKind) "$($environment.GetValueKind('Path'))"
        Check "$s leaves nothing behind" (@(Leftovers $dir).Count -eq 0) ((Leftovers $dir) -join ', ')
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        $userPath = [string](Get-Item -LiteralPath $environmentKey).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        Check "$s a second install adds the folder to PATH once" (($status -eq 0) -and @($userPath -split ';' | Where-Object { $_ -ieq $dir }).Count -eq 1 -and $out -match 'already on your PATH') $out

        # An update while the installed cxt.exe runs: it is moved aside, not
        # overwritten, and removed by the next install once it has ended.
        $running = Start-Process -FilePath "$dir\cxt.exe" -ArgumentList 'sleep', '30' -PassThru -WindowStyle Hidden
        try {
            Start-Sleep -Milliseconds 500
            Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
            Check "$s updates while the old cxt.exe runs" ($status -eq 0 -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.2') $out
            Check "$s keeps the running program aside, hidden" (@(Leftovers $dir | Where-Object { $_.Name -like '.cxt-old-*.exe' -and ($_.Attributes -band [IO.FileAttributes]::Hidden) }).Count -eq 1) ((Leftovers $dir) -join ', ')
        } finally {
            Stop-Process -Id $running.Id -Force -ErrorAction SilentlyContinue
            $running.WaitForExit()
        }
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s the next install removes what the last one moved aside" ($status -eq 0 -and @(Leftovers $dir).Count -eq 0) $out

        # CXT_SHA256 pins the program.
        $dir = NewDir "$shell-pinned"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir; CXT_SHA256 = (Sha256 $v2) }
        Check "$s installs a program whose sha256 is CXT_SHA256" ($status -eq 0 -and $out -match 'sha256 is CXT_SHA256') $out
        $other = '0' * 64
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir; CXT_SHA256 = $other }
        Check "$s refuses a program whose sha256 is not CXT_SHA256" ($status -ne 0 -and $out -match "not CXT_SHA256 $other\. Nothing was installed\.") $out
        Check "$s ... and keeps the installed one" ((Printed "$dir\cxt.exe") -eq 'cxt 0.9.2' -and @(Leftovers $dir).Count -eq 0) $out
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir; CXT_SHA256 = 'ABC' }
        Check "$s refuses a CXT_SHA256 that is not 64 hex digits" ($status -ne 0 -and $out -match 'CXT_SHA256 must be the 64 lower-case hex digits') $out
        Install $shell @{ CXT_VERSION = '0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        Check "$s refuses a CXT_VERSION that is not a tag" ($status -ne 0 -and $out -match 'CXT_VERSION must be a release tag') $out

        # checksums.txt must match the zip.
        $bad = Release $v1
        [IO.File]::WriteAllText("$bad\checksums.txt", ('0' * 64) + "  cxt_windows_amd64.zip`n")
        $dir = NewDir "$shell-checksum"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $bad; CXT_INSTALL_DIR = $dir }
        Check "$s refuses a zip that checksums.txt does not match" ($status -ne 0 -and $out -match 'but checksums.txt says' -and -not (Test-Path -LiteralPath "$dir\cxt.exe")) $out

        # A zip with other entries is refused before anything is extracted.
        $cases = [ordered]@{
            'another entry'    = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md', 'version.dll')
            'CXT.EXE'          = @('CXT.EXE', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
            'a folder'         = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md', 'bin/')
            'a missing file'   = @('cxt.exe', 'LICENSE', 'NOTICE')
        }
        foreach ($case in $cases.Keys) {
            $crafted = Release $v1 -Entries $cases[$case]
            $dir = NewDir "$shell-crafted-$($case -replace '\W', '')"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $crafted; CXT_INSTALL_DIR = $dir }
            Check "$s refuses a zip with $case" ($status -ne 0 -and $out -match 'not exactly cxt.exe, LICENSE, NOTICE, THIRD_PARTY_NOTICES.md' -and @(Leftovers $dir).Count -eq 0 -and -not (Test-Path -LiteralPath "$dir\cxt.exe")) $out
        }

        # A program that does not print the release's version replaces
        # nothing.
        $dir = NewDir "$shell-wrong"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        Install $shell @{ CXT_VERSION = 'v0.9.3'; CXT_ASSET_DIR = $rWrong; CXT_INSTALL_DIR = $dir }
        Check "$s refuses a program that prints another version" ($status -ne 0 -and $out -match "printed 'cxt 0.9.9'" -and $out -match 'Nothing was replaced') $out
        Check "$s ... and keeps the installed one" ((Printed "$dir\cxt.exe") -eq 'cxt 0.9.1' -and @(Leftovers $dir).Count -eq 0) ((Leftovers $dir) -join ', ')

        # An install that stopped between its renames: cxt.exe is gone and
        # .cxt-old-*.exe is there. The next install puts it back first, so
        # a failed install leaves a cxt.exe, and a good one replaces it.
        $dir = NewDir "$shell-orphan"
        Copy-Item -LiteralPath $v1 -Destination "$dir\.cxt-old-0123456789ab.exe"
        Install $shell @{ CXT_VERSION = 'v0.9.3'; CXT_ASSET_DIR = $rWrong; CXT_INSTALL_DIR = $dir }
        Check "$s puts an orphaned .cxt-old back before anything else" ($status -ne 0 -and $out -match 'an earlier install stopped halfway' -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.1') $out
        Remove-Item -LiteralPath "$dir\cxt.exe"
        Copy-Item -LiteralPath $v1 -Destination "$dir\.cxt-old-0123456789ab.exe"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s ... and then installs over it" ($status -eq 0 -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.2' -and @(Leftovers $dir).Count -eq 0) $out

        # The zip for this computer's Windows: Windows sets the architecture
        # variables of each new 64-bit process itself, so this runs as what
        # it is, x64 on windows-latest and Arm on windows-11-arm. Windows on
        # Arm gets the Arm program when the release has one, and the x64 one
        # otherwise.
        $dir = NewDir "$shell-arch"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s Windows on $windowsArch installs cxt_windows_$($archOf[$windowsArch]).zip of a release with both" ($status -eq 0 -and $out -match "Downloading cxt_windows_$($archOf[$windowsArch]).zip") $out
        if ($windowsArch -eq 'ARM64') {
            $dir = NewDir "$shell-arm-fallback"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
            Check "$s Windows on Arm installs the x64 program when there is no Arm one" ($status -eq 0 -and $out -match 'has no Arm program' -and $out -match 'Downloading cxt_windows_amd64.zip') $out
        } else {
            Write-Output "skip $s the x64 program on Windows on Arm: this is $windowsArch Windows (the windows-11-arm job runs it)"
        }

        # An administrator's PowerShell installs only into a folder named
        # with CXT_INSTALL_DIR.
        if ($elevated) {
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1 }
            Check "$s refuses an administrator's PowerShell without CXT_INSTALL_DIR" ($status -ne 0 -and $out -match 'runs as administrator') $out
        } else {
            Write-Output "skip $s an administrator's PowerShell: this one is not elevated"
        }
    }
} finally {
    $environment = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
        if ($null -eq $savedPath) { $environment.DeleteValue('Path', $false) } else { $environment.SetValue('Path', $savedPath, $savedKind) }
    } finally {
        $environment.Close()
    }
    Remove-Item -LiteralPath $T -Recurse -Force -ErrorAction SilentlyContinue
}

if ($script:failures -ne 0) {
    Write-Output "test-install-ps1: $($script:failures) check(s) failed"
    exit 1
}
Write-Output 'test-install-ps1: all checks passed'
# The last install a case ran may have failed on purpose; its exit code must
# not become this script's.
exit 0
