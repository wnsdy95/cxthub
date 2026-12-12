# Runs the commands that cxt 0.3.2's update runs on a new program before it
# installs it (cli/internal/adapters/selfupdate/smoke.go at v0.3.2) against a
# Windows cxt.exe, on Windows, in a scratch home:
#
#   cxt version                                   prints exactly "cxt VERSION\n"
#   cxt hook --provider claude --event Stop       exit 0, nothing on stdout
#   cxt hook --provider claude --event UserPromptSubmit
#   cxt git-hook wake post-commit 1
#   cxt git-hook segment-collect
#
# Each gets "{}" on standard input, as Claude Code gives a hook its event.
# A hook must not print a "cxt hook:" line or a panic on standard error,
# nor note a crash in the scratch home. Used by the cli-windows job of
# .github/workflows/ci.yml on each change's own build, and by the
# release-windows-snapshot job on the Windows programs a release snapshot
# publishes:
#
#   pwsh -File scripts/windows-smoke.ps1 -Program C:\path\cxt.exe -Version X.Y.Z
#
# It runs in Windows PowerShell 5.1 and in PowerShell 7.
param(
    [Parameter(Mandatory = $true)] [string] $Program,
    [Parameter(Mandatory = $true)] [string] $Version
)
Set-StrictMode -Version 3.0
$ErrorActionPreference = 'Stop'

# A cxt.exe that does not start at once, as when an antivirus scans a new
# program, still gets its time.
$timeoutMilliseconds = 60000

$Program = (Resolve-Path -LiteralPath $Program).Path
$scratch = Join-Path ([IO.Path]::GetTempPath()) ('cxt-smoke-' + [Guid]::NewGuid().ToString('N'))
$homeDir = Join-Path $scratch 'home'
$workDir = Join-Path $scratch 'work'
$roaming = Join-Path $homeDir 'AppData\Roaming'
$local = Join-Path $homeDir 'AppData\Local'
foreach ($dir in @($homeDir, $workDir, $roaming, $local)) {
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
}

# Invoke-Smoke ARGUMENTS EXPECTED runs cxt.exe with ARGUMENTS in the scratch
# home and working folder, and fails unless it exits 0 and prints exactly
# EXPECTED on standard output.
function Invoke-Smoke([string[]] $Arguments, [string] $Expected) {
    $line = 'cxt ' + ($Arguments -join ' ')
    $info = New-Object System.Diagnostics.ProcessStartInfo
    $info.FileName = $Program
    # None of the arguments has a space or a quote.
    $info.Arguments = $Arguments -join ' '
    $info.UseShellExecute = $false
    $info.RedirectStandardInput = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $info.WorkingDirectory = $workDir
    # As 0.3.2's smoke test: none of the person's CXT_, GIT_ or XDG_
    # variables, a home of its own (on Windows, also the profile and
    # application data folders), automatic updates off, and Git kept from
    # reading any configuration or looking above the scratch folder.
    $environment = $info.EnvironmentVariables
    foreach ($name in @($environment.Keys)) {
        if ($name -match '^(CXT_|GIT_|XDG_)' -or @('HOME', 'CI', 'HOMEDRIVE', 'HOMEPATH') -contains $name) {
            $environment.Remove($name)
        }
    }
    $environment['HOME'] = $homeDir
    $environment['USERPROFILE'] = $homeDir
    $environment['APPDATA'] = $roaming
    $environment['LOCALAPPDATA'] = $local
    $environment['CXT_AUTO_UPDATE'] = 'off'
    $environment['GIT_CEILING_DIRECTORIES'] = $scratch
    $environment['GIT_CONFIG_NOSYSTEM'] = '1'
    $environment['GIT_CONFIG_GLOBAL'] = 'NUL'
    $environment['XDG_CONFIG_HOME'] = Join-Path $homeDir '.config'
    $environment['XDG_CACHE_HOME'] = Join-Path $homeDir '.cache'

    $process = [System.Diagnostics.Process]::Start($info)
    $stdout = $process.StandardOutput.ReadToEndAsync()
    $stderr = $process.StandardError.ReadToEndAsync()
    # A command that does not read its input, as `cxt version`, may end
    # before "{}" is written; 0.3.2's smoke test (Go's os/exec) ignores
    # that too. What counts is how the command ends and what it prints.
    try { $process.StandardInput.Write('{}') } catch { }
    try { $process.StandardInput.Close() } catch { }
    if (-not $process.WaitForExit($timeoutMilliseconds)) {
        $process.Kill()
        throw "``$line`` did not finish within $($timeoutMilliseconds / 1000) s"
    }
    $process.WaitForExit()
    $out = $stdout.Result
    $err = $stderr.Result
    if ($process.ExitCode -ne 0) {
        throw "``$line`` exited with status $($process.ExitCode); standard error: $err"
    }
    if ($out -cne $Expected) {
        throw "``$line`` printed '$out' on standard output, not '$Expected'"
    }
    foreach ($errLine in ($err -split "`n")) {
        $errLine = $errLine.Trim()
        if ($errLine.Contains('recovered from a panic') -or $errLine.StartsWith('panic:') -or
            ($Arguments[0] -eq 'hook' -and $errLine.StartsWith('cxt hook:'))) {
            throw "``$line`` failed: $errLine"
        }
    }
    $crashes = Join-Path $homeDir '.cxt\update\crashes'
    if ((Test-Path -LiteralPath $crashes) -and (Get-Content -LiteralPath $crashes -Raw).Trim()) {
        throw "``$line`` noted a crash: $(Get-Content -LiteralPath $crashes -Raw)"
    }
    Write-Output "ok   $line"
}

try {
    Invoke-Smoke @('version') "cxt $Version`n"
    Invoke-Smoke @('hook', '--provider', 'claude', '--event', 'Stop') ''
    Invoke-Smoke @('hook', '--provider', 'claude', '--event', 'UserPromptSubmit') ''
    Invoke-Smoke @('git-hook', 'wake', 'post-commit', '1') ''
    Invoke-Smoke @('git-hook', 'segment-collect') ''
    Write-Output "$Program passes the smoke test of cxt 0.3.2's update as cxt $Version"
} finally {
    Remove-Item -LiteralPath $scratch -Recurse -Force -ErrorAction SilentlyContinue
}
