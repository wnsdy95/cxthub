# Tests distrib/install.ps1 on Windows without the network. Each install case
# runs the script as a person does (its text piped to Invoke-Expression, in a
# PowerShell of its own) against a fake release in a folder: zips, checksums.txt
# and cxt-release-2.txt signed with a throwaway key, which the test-only
# variables CXT_INSTALL_TEST, CXT_ASSET_DIR and CXT_ALLOWED_SIGNERS make the
# script read and trust. The programs in the fake releases are stand-ins built
# with Go: `version` prints "cxt <version>", `sleep N` runs for N seconds. The
# script's own functions (the latest tag, the statement, the swap) are also
# tested one by one.
#
#   pwsh -File scripts/test-install-ps1.ps1 [-Shells powershell,pwsh] [-Snapshot DIST -SnapshotVersion X.Y.Z]
#
# Each install case runs once in each shell given (default: Windows PowerShell
# 5.1, and PowerShell 7 when it is installed). With -Snapshot, the release
# snapshot in DIST (goreleaser's dist folder) is installed too, twice, and
# each time put through scripts/windows-smoke.ps1. Needs Windows, Go and
# ssh-keygen (OpenSSH 8.1 or later, on PATH or Git for Windows'). It adds
# folders to the user's PATH (HKCU\Environment) as the install script does,
# and puts the value back as it was at the end: run it on a CI runner or a
# computer you do not mind that on. The release-windows-snapshot job of
# .github/workflows/ci.yml runs it.
param(
    [string[]] $Shells = @(),
    [string] $Snapshot = '',
    [string] $SnapshotVersion = ''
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

# Run FILE ARGUMENTS runs a program with an argument string as given (empty
# arguments included, which Windows PowerShell 5.1 would drop), and returns
# its exit code and output.
function Run([string] $File, [string] $Arguments) {
    $info = New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName = $File
    $info.Arguments = $Arguments
    $info.UseShellExecute = $false
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $process = [System.Diagnostics.Process]::Start($info)
    $stdout = $process.StandardOutput.ReadToEndAsync()
    $stderr = $process.StandardError.ReadToEndAsync()
    $process.WaitForExit()
    return @{ Code = $process.ExitCode; Out = ($stdout.Result + $stderr.Result) }
}

# --- the install script's own functions -------------------------------------
$parsed = [System.Management.Automation.Language.Parser]::ParseFile($installScript, [ref]$null, [ref]$null)
foreach ($name in @('Get-CxtReleaseSigners', 'Get-CxtLatestTag', 'Read-CxtStatement', 'Test-CxtZipEntries', 'New-CxtToken', 'Move-CxtHeld', 'Install-CxtProgram', 'Save-CxtDownload')) {
    $definition = $parsed.Find({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name }, $false)
    if (-not $definition) { throw "distrib/install.ps1 has no function $name" }
    . ([ScriptBlock]::Create($definition.Extent.Text))
}
function Throws([scriptblock] $Block, [string] $Says) {
    try { & $Block | Out-Null; return $false } catch { return $_.Exception.Message -match $Says }
}

# The latest release: the tag releases/latest redirects to, and nothing else.
Check 'latest: a redirect to /releases/tag/vX.Y.Z names it' ((Get-CxtLatestTag 'https://github.com/wnsdy95/cxthub/releases/tag/v0.4.0') -ceq 'v0.4.0') ''
Check 'latest: a relative redirect names it too' ((Get-CxtLatestTag '/wnsdy95/cxthub/releases/tag/v0.4.1') -ceq 'v0.4.1') ''
foreach ($bad in @('', 'https://github.com/wnsdy95/cxthub/releases', 'https://github.com/wnsdy95/cxthub/releases/tag/v0.4.0-rc.1',
        "https://github.com/wnsdy95/cxthub/releases/tag/v0.4.0`n", 'https://github.com/wnsdy95/cxthub/releases/tag/v0.4.0/x')) {
    Check "latest: refuses '$($bad -replace "`n", '\n')'" (Throws { Get-CxtLatestTag $bad } 'names no release vX.Y.Z') ''
}

# The statement: its first lines, its Windows lines, and what it skips.
$h1 = 'a' * 64
$h2 = 'b' * 64
function StatementBytes([string[]] $Lines) { [Text.Encoding]::ASCII.GetBytes((($Lines -join "`n") + "`n")) }
$head = @('cxt-release 2', 'version 0.4.0', 'tag v0.4.0', 'auto-after 2026-12-10T09:00:00Z')
$read = Read-CxtStatement (StatementBytes ($head + @("platform linux_amd64 cxt_linux_amd64.tar.gz $h1 cxt $h2", 'later-keyword with fields', "platform windows_amd64 cxt_windows_amd64.zip $h1 cxt.exe $h2", 'platform plan9_amd64'))) '0.4.0'
Check 'statement: reads the Windows line and skips the others' ($read.Count -eq 1 -and $read['windows_amd64'].Archive -ceq 'cxt_windows_amd64.zip' -and $read['windows_amd64'].ArchiveSha256 -ceq $h1 -and $read['windows_amd64'].ProgramSha256 -ceq $h2) ''
$statementCases = [ordered]@{
    'another version'     = @{ Lines = @('cxt-release 2', 'version 0.4.1', 'tag v0.4.1', 'auto-after 2026-12-10T09:00:00Z'); Says = 'is not the statement of release v0.4.0' }
    'format 1'            = @{ Lines = @('cxt-release 1', 'version 0.4.0', 'tag v0.4.0', 'auto-after 2026-12-10T09:00:00Z'); Says = 'is not the statement of release v0.4.0' }
    'a required feature'  = @{ Lines = $head + @('require zstd'); Says = "requires 'zstd'" }
    'a Windows line twice' = @{ Lines = $head + @("platform windows_amd64 cxt_windows_amd64.zip $h1 cxt.exe $h2", "platform windows_amd64 cxt_windows_amd64.zip $h1 cxt.exe $h2"); Says = 'lists windows_amd64 twice' }
    'another archive'     = @{ Lines = $head + @("platform windows_amd64 cxt.zip $h1 cxt.exe $h2"); Says = 'the windows_amd64 line of cxt-release-2.txt is malformed' }
    'a field more'        = @{ Lines = $head + @("platform windows_arm64 cxt_windows_arm64.zip $h1 cxt.exe $h2 more"); Says = 'the windows_arm64 line of cxt-release-2.txt is malformed' }
    'two spaces'          = @{ Lines = $head + @("platform  windows_amd64 cxt_windows_amd64.zip $h1 cxt.exe $h2"); Says = 'line 5 is malformed' }
}
foreach ($case in $statementCases.Keys) {
    $c = $statementCases[$case]
    Check "statement: refuses $case" (Throws { Read-CxtStatement (StatementBytes $c.Lines) '0.4.0' } $c.Says) ''
}
Check 'statement: refuses CR' (Throws { Read-CxtStatement ([Text.Encoding]::ASCII.GetBytes("cxt-release 2`r`nversion 0.4.0`n")) '0.4.0' } 'not printable ASCII or LF') ''

# The zip's entries.
Check 'entries: exactly the four' (-not (Throws { Test-CxtZipEntries @('LICENSE', 'cxt.exe', 'NOTICE', 'THIRD_PARTY_NOTICES.md') 'x.zip' } '.')) ''
foreach ($names in @(@('cxt.exe', 'cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'), @('../cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'),
        @('C:/cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'), @('/cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'))) {
    Check "entries: refuses $($names -join ', ')" (Throws { Test-CxtZipEntries $names 'x.zip' } 'not exactly cxt.exe, LICENSE, NOTICE, THIRD_PARTY_NOTICES.md') ''
}

# The swap puts the old program back when the new one cannot be moved in:
# here another handle holds it without sharing it for deletion.
$swap = Join-Path $T 'swap'
New-Item -ItemType Directory -Path $swap | Out-Null
[IO.File]::WriteAllText("$swap\cxt.exe", 'old')
[IO.File]::WriteAllText("$swap\.cxt-next-x.exe", 'new')
$holder = [IO.File]::Open("$swap\.cxt-next-x.exe", 'Open', 'Read', 'Read')
try {
    $rolledBack = Throws { Install-CxtProgram "$swap\.cxt-next-x.exe" "$swap\cxt.exe" } '.'
} finally {
    $holder.Dispose()
}
Check 'swap: a new program that cannot be moved in puts the old one back' ($rolledBack -and [IO.File]::ReadAllText("$swap\cxt.exe") -ceq 'old' -and @(Get-ChildItem -LiteralPath $swap -Filter '.cxt-old-*' -Force).Count -eq 0) ((Get-ChildItem -LiteralPath $swap -Force | ForEach-Object Name) -join ', ')
$old = Install-CxtProgram "$swap\.cxt-next-x.exe" "$swap\cxt.exe"
Check 'swap: otherwise the new program is in, and the old one aside' ([IO.File]::ReadAllText("$swap\cxt.exe") -ceq 'new' -and $old -and [IO.File]::ReadAllText($old) -ceq 'old') ''

# Downloads: a request with no answer, or a server error, is made again; a
# file the release lacks is missing only when the server says so (404). The
# requests are stand-ins: each takes the next of $script:answers, where
# 'ok' writes the file, 'none' fails as a closed connection does, and a
# number is that HTTP answer.
class CxtTestHttpError : System.Exception {
    [object] $Response
    CxtTestHttpError([int] $Status) : base("The remote server returned an error: ($Status).") {
        $this.Response = [pscustomobject]@{ StatusCode = $Status }
    }
}
$script:answers = @()
$script:requests = 0
$fakeRequest = {
    param($Uri, $File)
    $answer = $script:answers[$script:requests]
    $script:requests++
    if ($answer -ceq 'ok') { [IO.File]::WriteAllText($File, 'downloaded'); return }
    if ($answer -ceq 'none') { throw [System.Net.WebException]::new('The connection was closed unexpectedly.', [System.Net.WebExceptionStatus]::ConnectionClosed) }
    throw [CxtTestHttpError]::new([int]$answer)
}
$downloaded = Join-Path $T 'downloaded'
$downloadCases = [ordered]@{
    'an optional file the release lacks is missing'                 = @{ Answers = @('404'); Optional = $true; Result = $false; Requests = 1 }
    'a closed connection before a 404 is tried again, then missing' = @{ Answers = @('none', '404'); Optional = $true; Result = $false; Requests = 2 }
    'a closed connection is tried again'                            = @{ Answers = @('none', 'ok'); Optional = $false; Result = $true; Requests = 2 }
    'server errors are tried again'                                 = @{ Answers = @('503', '502', 'ok'); Optional = $false; Result = $true; Requests = 3 }
    'no answer three times is an error, also for an optional file'  = @{ Answers = @('none', 'none', 'none', 'ok'); Optional = $true; Says = 'closed unexpectedly'; Requests = 3 }
    'a required file the release lacks is an error at once'         = @{ Answers = @('404', 'ok'); Optional = $false; Says = '\(404\)'; Requests = 1 }
    'any other answer is an error at once'                          = @{ Answers = @('403', 'ok'); Optional = $true; Says = '\(403\)'; Requests = 1 }
}
foreach ($case in $downloadCases.Keys) {
    $c = $downloadCases[$case]
    $script:answers = $c.Answers
    $script:requests = 0
    Remove-Item -LiteralPath $downloaded -Force -ErrorAction SilentlyContinue
    $result = $null
    $said = $null
    try {
        $result = Save-CxtDownload 'https://example.invalid/releases/download/v0.4.0/file' $downloaded -Optional:$c.Optional -Request $fakeRequest -Wait 0 6>$null
    } catch {
        $said = $_.Exception.Message
    }
    if ($c.ContainsKey('Says')) {
        $ok = $null -ne $said -and $said -match $c.Says -and $script:requests -eq $c.Requests
    } else {
        $ok = $null -eq $said -and $result -eq $c.Result -and $script:requests -eq $c.Requests -and ((Test-Path -LiteralPath $downloaded) -eq $c.Result)
    }
    Check "download: $case" $ok "result '$result', error '$said', $($script:requests) requests"
}

# The release keys it trusts are distrib/allowed_signers' (also checked by
# scripts/test-install.sh).
$listed = @(Get-Content -LiteralPath (Join-Path $root 'distrib\allowed_signers') | Where-Object { $_ -and -not $_.StartsWith('#') })
$embedded = @((Get-CxtReleaseSigners) -split "`r?`n" | Where-Object { $_ })
Check 'the release keys are those of distrib/allowed_signers' (($listed -join "`n") -ceq ($embedded -join "`n")) ''

# --- ssh-keygen and a throwaway release key -------------------------------------
$keygen = Get-Command ssh-keygen -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if ($keygen) { $keygenPath = $keygen.Source } else { $keygenPath = 'C:\Program Files\Git\usr\bin\ssh-keygen.exe' }
if (-not (Test-Path -LiteralPath $keygenPath)) { throw 'no ssh-keygen: install the OpenSSH Client or Git for Windows' }
$keygenDir = Split-Path -Parent $keygenPath
$ssh = Join-Path $keygenDir 'ssh.exe'
if (Test-Path -LiteralPath $ssh) { Write-Output "ssh-keygen: $keygenPath ($((Run $ssh '-V').Out.Trim()))" } else { Write-Output "ssh-keygen: $keygenPath" }
$made = Run $keygenPath "-q -t ed25519 -N `"`" -C cxt-install-test -f `"$T\key`""
if ($made.Code -ne 0) { throw "ssh-keygen could not make a key: $($made.Out)" }
$signersFile = Join-Path $T 'allowed_signers'
[IO.File]::WriteAllText($signersFile, 'cxt-release namespaces="cxt-release" ' + (Get-Content -LiteralPath "$T\key.pub" -Raw).Trim() + "`n")
function Sign([string] $File) {
    $signed = Run $keygenPath "-Y sign -f `"$T\key`" -n cxt-release `"$File`""
    if ($signed.Code -ne 0) { throw "ssh-keygen could not sign $($File): $($signed.Out)" }
}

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
# Standin VERSION: a cxt.exe that prints "cxt VERSION".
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
# Zip PATH PROGRAM ENTRIES writes a zip with ENTRIES: PROGRAM for each one
# named like cxt.exe, a folder for a name ending in '/', a short text else.
function Zip([string] $Path, [string] $Program, [string[]] $Entries) {
    $zip = [IO.Compression.ZipFile]::Open($Path, [IO.Compression.ZipArchiveMode]::Create)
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
}

# Release PROGRAM [-Version X.Y.Z] [-Entries NAMES] [-Arm] [-Statement KIND]:
# a fake release folder with cxt_windows_amd64.zip (and cxt_windows_arm64.zip
# with -Arm) holding PROGRAM as cxt.exe and the three other files, or the
# entries NAMES, checksums.txt, and cxt-release-2.txt with its signature.
# KIND is good, none (no statement), unsigned (no signature), tampered
# (changed after signing), other-version (signed, of another release),
# other-program (signed, with another sha256 of cxt.exe) or other-zip (the
# zip changed after signing).
function Release([string] $Program, [string] $Version = '0.9.1', [string[]] $Entries = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'),
    [switch] $Arm, [string] $Statement = 'good') {
    $dir = Join-Path $T ('release\' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
    New-Item -ItemType Directory -Path $dir | Out-Null
    $arches = @('amd64')
    if ($Arm) { $arches += 'arm64' }
    $sums = @()
    $lines = @('cxt-release 2', "version $Version", "tag v$Version", 'auto-after 2026-12-01T00:00:00Z')
    if ($Statement -eq 'other-version') { $lines = @('cxt-release 2', 'version 9.9.9', 'tag v9.9.9', 'auto-after 2026-12-01T00:00:00Z') }
    $programSha = Sha256 $Program
    if ($Statement -eq 'other-program') { $programSha = 'c' * 64 }
    foreach ($arch in $arches) {
        $name = "cxt_windows_$arch.zip"
        Zip (Join-Path $dir $name) $Program $Entries
        $sums += "$(Sha256 (Join-Path $dir $name))  $name"
        $lines += "platform windows_$arch $name $(Sha256 (Join-Path $dir $name)) cxt.exe $programSha"
    }
    [IO.File]::WriteAllText((Join-Path $dir 'checksums.txt'), (($sums -join "`n") + "`n"))
    if ($Statement -ne 'none') {
        $file = Join-Path $dir 'cxt-release-2.txt'
        [IO.File]::WriteAllBytes($file, [Text.Encoding]::ASCII.GetBytes(($lines -join "`n") + "`n"))
        if ($Statement -ne 'unsigned') { Sign $file }
        if ($Statement -eq 'tampered') { [IO.File]::AppendAllText($file, "note changed after signing`n") }
        if ($Statement -eq 'other-zip') { Zip (Join-Path $dir 'cxt_windows_amd64.zip.tmp') $Program ($Entries + @('extra')); Move-Item -Force (Join-Path $dir 'cxt_windows_amd64.zip.tmp') (Join-Path $dir 'cxt_windows_amd64.zip') }
    }
    return $dir
}

# --- running the install script -------------------------------------------
$elevated = (New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
# The architecture of this Windows, as install.ps1 reads it.
$windowsArch = (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment' -Name PROCESSOR_ARCHITECTURE).PROCESSOR_ARCHITECTURE
$archOf = @{ AMD64 = 'amd64'; ARM64 = 'arm64' }
$environmentKey = 'HKCU:\Environment'
$savedPath = (Get-Item -LiteralPath $environmentKey).GetValue('Path', $null, 'DoNotExpandEnvironmentNames')
$savedKind = $null
if ($null -ne $savedPath) { $savedKind = (Get-Item -LiteralPath $environmentKey).GetValueKind('Path') }

# Install SHELL ENV [-Keygen none|git] [-In DIR]: runs the install script in
# SHELL with the variables in the hashtable ENV, after the test-only ones
# that make it read the release from CXT_ASSET_DIR and trust the throwaway
# key. The ssh-keygen that signed comes first on its PATH; with -Keygen none
# no ssh-keygen nor git is on it, with -Keygen git only Git for Windows' git.
# With -In it runs in folder DIR. Sets $script:out and $script:status.
function Install([string] $Shell, [hashtable] $Environment, [string] $Keygen = 'path', [string] $In = $T) {
    $names = @('CXT_VERSION', 'CXT_SHA256', 'CXT_INSTALL_DIR', 'CXT_REPO', 'CXT_ASSET_DIR', 'CXT_INSTALL_TEST', 'CXT_ALLOWED_SIGNERS')
    $saved = @{}
    foreach ($name in $names) { $saved[$name] = [Environment]::GetEnvironmentVariable($name) }
    $savedProcessPath = $env:Path
    try {
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $null) }
        [Environment]::SetEnvironmentVariable('CXT_INSTALL_TEST', '1')
        [Environment]::SetEnvironmentVariable('CXT_ALLOWED_SIGNERS', $signersFile)
        foreach ($name in $Environment.Keys) { [Environment]::SetEnvironmentVariable($name, [string]$Environment[$name]) }
        $folders = @($env:Path -split ';' | Where-Object { $_ })
        if ($Keygen -eq 'path') {
            $env:Path = ((@($keygenDir) + $folders) -join ';')
        } else {
            $without = @($folders | Where-Object { -not (Holds $_ 'ssh-keygen.exe') -and -not (Holds $_ 'git.exe') })
            if ($Keygen -eq 'git') { $without = @($gitCmd) + $without }
            $env:Path = $without -join ';'
        }
        # As a person runs it; a failure's message is printed on one line,
        # as PowerShell may wrap the error it shows.
        $command = "try { Get-Content -Raw -LiteralPath '$installScript' | Invoke-Expression } catch { [Console]::Out.WriteLine('ERROR: ' + `$_.Exception.Message); exit 1 }"
        $previous = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        Push-Location -LiteralPath $In
        try {
            $script:out = (& $Shell -NoProfile -NonInteractive -Command $command 2>&1 | Out-String)
            $script:status = $LASTEXITCODE
        } finally {
            Pop-Location
            $ErrorActionPreference = $previous
        }
    } finally {
        $env:Path = $savedProcessPath
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    }
}
# Holds FOLDER FILE: whether the PATH entry FOLDER holds FILE; an entry that
# names no folder holds nothing.
function Holds([string] $Folder, [string] $File) {
    try { return [IO.File]::Exists([IO.Path]::Combine($Folder, $File)) } catch { return $false }
}
# Git for Windows' folder of git.exe, whose ssh-keygen install.ps1 also uses.
$gitCmd = 'C:\Program Files\Git\cmd'
$gitKeygen = 'C:\Program Files\Git\usr\bin\ssh-keygen.exe'
function NewDir([string] $Name) {
    $dir = Join-Path $T "dirs\$Name"
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    return $dir
}
function Printed([string] $Program) {
    if (-not (Test-Path -LiteralPath $Program)) { return '(no program)' }
    try { return (& $Program version | Out-String).Trim() } catch { return "(does not start: $($_.Exception.Message))" }
}
# Windows can hold a program's file for a moment after the program has ended.
# RemoveProgram tries again while the file is in use, and fails when it still
# is after $Seconds, or for any other reason at once.
function RemoveProgram([string] $Program, [int] $Seconds = 10) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        try {
            Remove-Item -LiteralPath $Program -ErrorAction Stop
            return
        } catch {
            $inUse = $_.Exception -is [IO.IOException] -or $_.Exception -is [UnauthorizedAccessException]
            if (-not $inUse -or $clock.Elapsed.TotalSeconds -ge $Seconds) { throw }
            Start-Sleep -Milliseconds 100
        }
    }
}
function Leftovers([string] $Dir) { @(Get-ChildItem -LiteralPath $Dir -Force -File | Where-Object { $_.Name -like '.cxt-*' }) }

try {
    $v1 = Standin '0.9.1'
    $v2 = Standin '0.9.2'
    $wrong = Standin '0.9.9'
    $r1 = Release $v1
    $r2 = Release $v2 -Version '0.9.2' -Arm
    $rWrong = Release $wrong -Version '0.9.3'

    # The helper itself: it waits for a program that ends, and fails for one
    # that goes on.
    $dir = NewDir 'remove-program'
    foreach ($seconds in @(2, 30)) {
        Copy-Item -LiteralPath $v1 -Destination "$dir\cxt.exe"
        $running = Start-Process -FilePath "$dir\cxt.exe" -ArgumentList 'sleep', "$seconds" -PassThru -WindowStyle Hidden
        try {
            if ($seconds -eq 2) {
                RemoveProgram "$dir\cxt.exe"
                Check 'RemoveProgram: waits for a program that is about to end' (-not (Test-Path -LiteralPath "$dir\cxt.exe")) ''
            } else {
                $refused = Throws { RemoveProgram "$dir\cxt.exe" 1 } '.'
                Check 'RemoveProgram: fails when the file stays in use' ($refused -and (Test-Path -LiteralPath "$dir\cxt.exe")) ''
            }
        } finally {
            Stop-Process -Id $running.Id -Force -ErrorAction SilentlyContinue
            $running.WaitForExit()
        }
    }

    foreach ($shell in $Shells) {
        $s = "[$shell]"

        # A fresh install of a signed release, then an update over it.
        $dir = NewDir "$shell-fresh"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        Check "$s installs a signed release into CXT_INSTALL_DIR" ($status -eq 0 -and (Test-Path -LiteralPath "$dir\cxt.exe") -and $out -match 'The statement is signed by a cxt release key') $out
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
        if (Test-Path -LiteralPath "$dir\cxt.exe") {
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
        } else {
            Fail "$s updates while the old cxt.exe runs" 'the fresh install installed nothing to run'
        }
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s the next install removes what the last one moved aside" ($status -eq 0 -and @(Leftovers $dir).Count -eq 0) $out

        # CXT_SHA256 pins the program, also of a signed release.
        $dir = NewDir "$shell-pinned"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir; CXT_SHA256 = (Sha256 $v2) }
        Check "$s installs a signed program whose sha256 is CXT_SHA256" ($status -eq 0 -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.2') $out
        $other = '0' * 64
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir; CXT_SHA256 = $other }
        Check "$s refuses a release whose signed sha256 is not CXT_SHA256" ($status -ne 0 -and $out -match "not CXT_SHA256 $other\. Nothing was installed\.") $out
        Check "$s ... and keeps the installed one" ((Printed "$dir\cxt.exe") -eq 'cxt 0.9.2' -and @(Leftovers $dir).Count -eq 0) $out

        # Inputs it refuses before downloading anything, and a relative
        # CXT_INSTALL_DIR, taken in the folder it runs in.
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir; CXT_SHA256 = 'ABC' }
        Check "$s refuses a CXT_SHA256 that is not 64 hex digits" ($status -ne 0 -and $out -match 'CXT_SHA256 must be the 64 lower-case hex digits') $out
        Install $shell @{ CXT_VERSION = '0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
        Check "$s refuses a CXT_VERSION that is not a tag" ($status -ne 0 -and $out -match 'CXT_VERSION must be a release tag') $out
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = "$dir;C:\elsewhere" }
        Check "$s refuses a CXT_INSTALL_DIR with ';'" ($status -ne 0 -and $out -match "CXT_INSTALL_DIR must not hold ';'") $out
        $work = NewDir "$shell-work"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = 'relative\cxt' } -In $work
        Check "$s takes a relative CXT_INSTALL_DIR in the folder it runs in" ($status -eq 0 -and (Printed "$work\relative\cxt\cxt.exe") -eq 'cxt 0.9.1') $out

        # What the signature and the signed statement refuse.
        $signatureCases = [ordered]@{
            'a statement changed after signing'     = @{ Kind = 'tampered'; Says = 'is not signed by a cxt release key' }
            'a statement without a signature'       = @{ Kind = 'unsigned'; Says = 'is not signed by a cxt release key' }
            'a signed statement of another release' = @{ Kind = 'other-version'; Says = 'is not the statement of release v0.9.1' }
            'a program the statement does not name' = @{ Kind = 'other-program'; Says = 'cxt.exe in cxt_windows_amd64.zip has sha256 [0-9a-f]{64}, not c{64}' }
            'a zip the statement does not name'     = @{ Kind = 'other-zip'; Says = 'cxt_windows_amd64.zip has sha256 [0-9a-f]{64}, but the release says' }
            'a release without a statement'         = @{ Kind = 'none'; Says = 'has no signed statement cxt-release-2.txt' }
        }
        foreach ($case in $signatureCases.Keys) {
            $c = $signatureCases[$case]
            $release = Release $v1 -Statement $c.Kind
            $dir = NewDir "$shell-sig-$($c.Kind)"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $release; CXT_INSTALL_DIR = $dir }
            Check "$s refuses $case" ($status -ne 0 -and $out -match $c.Says -and -not (Test-Path -LiteralPath "$dir\cxt.exe") -and @(Leftovers $dir).Count -eq 0) $out
        }

        # A zip with other entries is refused before anything is extracted.
        $cases = [ordered]@{
            'another entry'     = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md', 'version.dll')
            'CXT.EXE'           = @('CXT.EXE', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
            'a folder'          = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md', 'bin/')
            'a missing file'    = @('cxt.exe', 'LICENSE', 'NOTICE')
            'cxt.exe twice'     = @('cxt.exe', 'cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
            'a path out of it'  = @('../cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
            'an absolute path'  = @('/cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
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
        RemoveProgram "$dir\cxt.exe"
        Copy-Item -LiteralPath $v1 -Destination "$dir\.cxt-old-0123456789ab.exe"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s ... and then installs over it" ($status -eq 0 -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.2' -and @(Leftovers $dir).Count -eq 0) $out
        # Another install's .cxt-next-* is not this one's to remove.
        [IO.File]::WriteAllText("$dir\.cxt-next-another.exe", 'in progress')
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s leaves another install's .cxt-next file alone" ($status -eq 0 -and (Test-Path -LiteralPath "$dir\.cxt-next-another.exe")) $out
        Remove-Item -LiteralPath "$dir\.cxt-next-another.exe"

        # The zip for this computer's Windows: Windows sets the architecture
        # variables of each new 64-bit process itself, so this runs as what
        # it is, x64 on windows-latest and Arm on windows-11-arm. Windows 11
        # on Arm gets the Arm program when the release has one, and the x64
        # one otherwise.
        $dir = NewDir "$shell-arch"
        Install $shell @{ CXT_VERSION = 'v0.9.2'; CXT_ASSET_DIR = $r2; CXT_INSTALL_DIR = $dir }
        Check "$s Windows on $windowsArch installs cxt_windows_$($archOf[$windowsArch]).zip of a release with both" ($status -eq 0 -and $out -match "Downloading cxt_windows_$($archOf[$windowsArch]).zip") $out
        if ($windowsArch -eq 'ARM64') {
            $dir = NewDir "$shell-arm-fallback"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir }
            Check "$s Windows 11 on Arm installs the x64 program when there is no Arm one" ($status -eq 0 -and $out -match 'has no Arm program' -and $out -match 'Downloading cxt_windows_amd64.zip') $out
        } else {
            Write-Output "skip $s the x64 program on Windows on Arm: this is $windowsArch Windows (the windows-11-arm job runs it)"
        }

        # Without an ssh-keygen on PATH, Git for Windows' verifies.
        if ((Holds $gitCmd 'git.exe') -and [IO.File]::Exists($gitKeygen)) {
            $dir = NewDir "$shell-gitkeygen"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir } -Keygen git
            Check "$s without ssh-keygen on PATH, verifies with Git for Windows' own" ($status -eq 0 -and $out -match 'The statement is signed by a cxt release key' -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.1') $out
            $release = Release $v1 -Statement tampered
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $release; CXT_INSTALL_DIR = $dir } -Keygen git
            Check "$s ... which refuses a statement changed after signing" ($status -ne 0 -and $out -match 'is not signed by a cxt release key') $out
        } else {
            Write-Output "skip $s Git for Windows' ssh-keygen: there is no $gitKeygen"
        }

        # Without an ssh-keygen, only CXT_SHA256 installs: checksums.txt then
        # checks the download.
        $dir = NewDir "$shell-nokeygen"
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir } -Keygen none
        Check "$s without ssh-keygen, refuses unless CXT_SHA256 is set, and says how" ($status -ne 0 -and $out -match 'cannot verify the signature of the release' -and $out -match 'CXT_SHA256' -and -not (Test-Path -LiteralPath "$dir\cxt.exe")) $out
        Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $r1; CXT_INSTALL_DIR = $dir; CXT_SHA256 = (Sha256 $v1) } -Keygen none
        Check "$s without ssh-keygen, installs the cxt.exe whose sha256 is CXT_SHA256" ($status -eq 0 -and $out -match 'installing only the cxt.exe whose sha256 is CXT_SHA256' -and (Printed "$dir\cxt.exe") -eq 'cxt 0.9.1') $out
        $checksumCases = [ordered]@{
            'no checksums.txt'                 = @{ Edit = { param($d) Remove-Item -LiteralPath "$d\checksums.txt" }; Says = 'cannot download checksums.txt' }
            'a checksums.txt without the zip'  = @{ Edit = { param($d) [IO.File]::WriteAllText("$d\checksums.txt", ('0' * 64) + "  cxt_linux_amd64.tar.gz`n") }; Says = 'checksums.txt of release v0.9.1 lists no cxt_windows_' }
            'a zip listed twice'               = @{ Edit = { param($d) $line = @(Get-Content -LiteralPath "$d\checksums.txt")[0]; [IO.File]::WriteAllText("$d\checksums.txt", "$line`n$line`n") }; Says = 'lists cxt_windows_amd64.zip twice' }
            'a zip checksums.txt does not match' = @{ Edit = { param($d) [IO.File]::WriteAllText("$d\checksums.txt", ('0' * 64) + "  cxt_windows_amd64.zip`n") }; Says = 'cxt_windows_amd64.zip has sha256 [0-9a-f]{64}, but the release says 0{64}' }
        }
        foreach ($case in $checksumCases.Keys) {
            $c = $checksumCases[$case]
            $release = Release $v1
            & $c.Edit $release
            $dir = NewDir "$shell-sums-$($case -replace '\W', '')"
            Install $shell @{ CXT_VERSION = 'v0.9.1'; CXT_ASSET_DIR = $release; CXT_INSTALL_DIR = $dir; CXT_SHA256 = (Sha256 $v1) } -Keygen none
            Check "$s without ssh-keygen, refuses $case" ($status -ne 0 -and $out -match $c.Says -and -not (Test-Path -LiteralPath "$dir\cxt.exe")) $out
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

    # The release snapshot itself, with a statement signed by the throwaway
    # key: installed twice, and each time put through 0.3.2's smoke test.
    if ($Snapshot) {
        $release = Join-Path $T 'snapshot'
        New-Item -ItemType Directory -Path $release | Out-Null
        $lines = @('cxt-release 2', "version $SnapshotVersion", "tag v$SnapshotVersion", 'auto-after 2026-12-01T00:00:00Z')
        foreach ($arch in @('amd64', 'arm64')) {
            $name = "cxt_windows_$arch.zip"
            Copy-Item -LiteralPath (Join-Path $Snapshot $name) -Destination $release
            $archive = [IO.Compression.ZipFile]::OpenRead((Join-Path $release $name))
            try {
                $program = Join-Path $T "snapshot-$arch.exe"
                [IO.Compression.ZipFileExtensions]::ExtractToFile(@($archive.Entries | Where-Object { $_.FullName -ceq 'cxt.exe' })[0], $program)
            } finally {
                $archive.Dispose()
            }
            $lines += "platform windows_$arch $name $(Sha256 (Join-Path $release $name)) cxt.exe $(Sha256 $program)"
        }
        Copy-Item -LiteralPath (Join-Path $Snapshot 'checksums.txt') -Destination $release
        [IO.File]::WriteAllBytes((Join-Path $release 'cxt-release-2.txt'), [Text.Encoding]::ASCII.GetBytes(($lines -join "`n") + "`n"))
        Sign (Join-Path $release 'cxt-release-2.txt')
        $dir = Join-Path $T 'snapshot install'
        foreach ($run in 1, 2) {
            Install 'pwsh' @{ CXT_VERSION = "v$SnapshotVersion"; CXT_ASSET_DIR = $release; CXT_INSTALL_DIR = $dir }
            Check "snapshot: install $run of cxt $SnapshotVersion" ($status -eq 0 -and $out -match "Downloading cxt_windows_$($archOf[$windowsArch]).zip" -and (Printed "$dir\cxt.exe") -eq "cxt $SnapshotVersion") $out
            try {
                $smoke = (& (Join-Path $PSScriptRoot 'windows-smoke.ps1') -Program "$dir\cxt.exe" -Version $SnapshotVersion | Out-String)
            } catch {
                $smoke = "ERROR: $($_.Exception.Message)"
            }
            Check "snapshot: install $run passes 0.3.2's smoke test" ($smoke -match 'passes the smoke test') $smoke
        }
        Check 'snapshot: the install folder holds only cxt.exe' (@(Get-ChildItem -LiteralPath $dir -Force | Where-Object { $_.Name -ne 'cxt.exe' }).Count -eq 0) ((Get-ChildItem -LiteralPath $dir -Force | ForEach-Object Name) -join ', ')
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
