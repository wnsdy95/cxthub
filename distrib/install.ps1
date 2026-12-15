# cxt installation script for Windows - https://github.com/wnsdy95/cxthub
#
#   irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex
#
# Installs the cxt program for Windows 10 and 11 (x64 or Arm) from a GitHub
# Release and puts its folder on the user's PATH. It runs in Windows
# PowerShell 5.1 and in PowerShell 7. Running it again updates cxt.
#
# It installs only what the owner signed. It downloads the release's
# statement cxt-release-2.txt and its signature, verifies the signature with
# ssh-keygen (OpenSSH 8.1 or later: Windows' OpenSSH Client, or Git for
# Windows' own) against the cxt release keys written below, and installs the
# zip and the cxt.exe whose sha256s the statement gives for this computer.
# Anyone who can change the release's files, but not sign, is refused.
# Without an ssh-keygen that can verify, it installs only with CXT_SHA256:
# the sha256 of cxt.exe from a statement checked by hand (SECURITY.md,
# "Checking a release by hand").
#
# Environment variables:
#   CXT_VERSION=vX.Y.Z      the release to install (default: the latest)
#   CXT_SHA256=<sha256>     the sha256 cxt.exe must have; nothing else is
#                           installed
#   CXT_INSTALL_DIR=<dir>   where to install (default:
#                           %LOCALAPPDATA%\Programs\cxt)
#   CXT_REPO=<owner/repo>   the repository whose releases to read
#
# The script only defines functions until its last line, which calls
# Install-Cxt, so a download cut short runs nothing. It never exits the PowerShell it runs in: a failure is
# an error, after which nothing was replaced.
#
# For tests only (scripts/test-install-ps1.ps1), and only with
# CXT_INSTALL_TEST=1: CXT_ASSET_DIR reads the release's files from a folder
# instead of GitHub, and CXT_ALLOWED_SIGNERS names a file of keys to trust
# instead of the release keys. Whoever can set them can change the program
# anyway.

# The cxt release keys, in ssh-keygen's allowed signers format: the key lines
# of distrib/allowed_signers, which scripts/test-install.sh keeps equal.
function Get-CxtReleaseSigners {
    @'
cxt-release namespaces="cxt-release" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBl+qhNkasnevBJgn4z0UNNZ5on9AwIFd/vqBS6fUYzi cxt release key 1
cxt-release namespaces="cxt-release" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFQHd2jovP3VE6XOdTHMTUEgDBBu/S+2AC7DC7lHnCQc cxt release key 2
'@
}

# Get-CxtLatestTag LOCATION: the tag that github.com/<repo>/releases/latest
# redirects to, as cxt itself reads it; only a vX.Y.Z tag.
function Get-CxtLatestTag([string] $Location) {
    if ($Location -cnotmatch '/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)\z') {
        throw "github.com answered '$Location' for the latest release, which names no release vX.Y.Z"
    }
    return $Matches[1]
}

# Read-CxtStatement BYTES VERSION: the Windows platform lines of the format 2
# statement cxt-release-2.txt of release VERSION (X.Y.Z), by platform:
# Archive, ArchiveSha256, ProgramSha256. It refuses a statement that is not
# printable ASCII with LF line endings, whose first four lines are not those
# of VERSION, that requires a feature this script does not know, or whose
# Windows line is not exactly
#   platform windows_<arch> cxt_windows_<arch>.zip <sha256> cxt.exe <sha256>
# or given twice. Other lines are skipped.
function Read-CxtStatement([byte[]] $Bytes, [string] $Version) {
    foreach ($byte in $Bytes) {
        if ($byte -ne 10 -and ($byte -lt 32 -or $byte -gt 126)) {
            throw 'cxt-release-2.txt holds a byte that is not printable ASCII or LF'
        }
    }
    $text = [Text.Encoding]::ASCII.GetString($Bytes)
    if (-not $text.EndsWith("`n")) { throw 'cxt-release-2.txt does not end with a line end' }
    $lines = $text.Substring(0, $text.Length - 1).Split("`n")
    if ($lines.Count -lt 4 -or $lines[0] -cne 'cxt-release 2' -or $lines[1] -cne "version $Version" -or
        $lines[2] -cne "tag v$Version" -or $lines[3] -cnotmatch '^auto-after [0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z\z') {
        throw "cxt-release-2.txt is not the statement of release v${Version}: it begins '$($lines[0..([Math]::Min(3, $lines.Count - 1))] -join ' | ')'"
    }
    $platforms = @{}
    for ($i = 4; $i -lt $lines.Count; $i++) {
        $fields = $lines[$i].Split(' ')
        if ($fields[0] -cnotmatch '^[a-z][a-z0-9-]*\z' -or @($fields | Where-Object { $_ -eq '' }).Count -gt 0) {
            throw "cxt-release-2.txt line $($i + 1) is malformed"
        }
        if ($fields[0] -ceq 'require') {
            throw "cxt-release-2.txt requires '$($lines[$i].Substring(8))', which this install script does not know: run the newest install script"
        }
        if ($fields[0] -cne 'platform' -or $fields.Count -lt 2 -or $fields[1] -cnotmatch '^windows_(amd64|arm64)\z') { continue }
        $platform = $fields[1]
        if ($platforms.ContainsKey($platform)) { throw "cxt-release-2.txt lists $platform twice" }
        if ($fields.Count -ne 6 -or $fields[2] -cne "cxt_$platform.zip" -or $fields[3] -cnotmatch '^[0-9a-f]{64}\z' -or
            $fields[4] -cne 'cxt.exe' -or $fields[5] -cnotmatch '^[0-9a-f]{64}\z') {
            throw "the $platform line of cxt-release-2.txt is malformed"
        }
        $platforms[$platform] = @{ Archive = $fields[2]; ArchiveSha256 = $fields[3]; ProgramSha256 = $fields[5] }
    }
    return $platforms
}

# Get-CxtKeygens: the ssh-keygen programs that may verify a signature, in
# the order to try them: the one on PATH (Windows' OpenSSH Client), then Git
# for Windows' own, which cxt needs anyway.
function Get-CxtKeygens {
    $found = @()
    $onPath = Get-Command ssh-keygen -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($onPath) { $found += $onPath.Source }
    try {
        # git.exe is in Git\cmd, Git\bin or Git\mingw64\bin, and Git's
        # ssh-keygen.exe in Git\usr\bin.
        $git = Get-Command git -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($git) {
            $dir = [IO.Path]::GetDirectoryName($git.Source)
            foreach ($root in @([IO.Path]::GetDirectoryName($dir), [IO.Path]::GetDirectoryName([IO.Path]::GetDirectoryName($dir)))) {
                if (-not $root) { continue }
                $candidate = [IO.Path]::Combine($root, 'usr\bin\ssh-keygen.exe')
                if ([IO.File]::Exists($candidate)) {
                    if ($found -notcontains $candidate) { $found += $candidate }
                    break
                }
            }
        }
    } catch {
        # No Git for Windows to fall back to.
    }
    return $found
}

# Test-CxtSignature DIR SIGNATURES KEYGENS checks the signatures, files of
# DIR named in SIGNATURES, of DIR\cxt-release-2.txt, one after the other,
# with ssh-keygen -Y verify against the allowed signers file
# DIR\allowed_signers, in the namespace cxt-release; one is enough. It uses
# the first program of KEYGENS that can verify signatures (OpenSSH 8.1 or
# later), and returns Status 'verified', 'failed' (no signature verifies) or
# 'unsupported' (no program of KEYGENS can verify), and Detail.
#
# ssh-keygen reads the statement from its standard input, which cmd's '<'
# gives it byte for byte, as SECURITY.md checks it by hand. A pipe from
# Windows PowerShell 5.1 would not: it may begin with a byte order mark.
function Test-CxtSignature([string] $Dir, [string[]] $Signatures, [string[]] $Keygens) {
    $cmd = [IO.Path]::Combine([Environment]::SystemDirectory, 'cmd.exe')
    $cannot = @()
    foreach ($keygen in @($Keygens)) {
        $detail = ''
        $verifies = $true
        foreach ($signature in $Signatures) {
            if ($signature -cnotmatch '^[A-Za-z0-9._-]+\z') { throw "not a signature file name: $signature" }
            $info = New-Object System.Diagnostics.ProcessStartInfo
            $info.FileName = $cmd
            # cmd /s runs what is between the outer quotes as it is. The
            # program's path comes from a variable, so that none of its
            # characters means anything to cmd; the other names are fixed.
            $info.Arguments = '/d /v:off /s /c ""%CXT_KEYGEN%" -Y verify -f allowed_signers -I cxt-release -n cxt-release -s ' + $signature + ' < cxt-release-2.txt"'
            $info.EnvironmentVariables['CXT_KEYGEN'] = $keygen
            $info.WorkingDirectory = $Dir
            $info.UseShellExecute = $false
            $info.CreateNoWindow = $true
            $info.RedirectStandardOutput = $true
            $info.RedirectStandardError = $true
            try {
                $process = [System.Diagnostics.Process]::Start($info)
            } catch {
                $cannot += "cmd.exe does not start ($($_.Exception.Message))"
                $verifies = $false
                break
            }
            $stdout = $process.StandardOutput.ReadToEndAsync()
            $stderr = $process.StandardError.ReadToEndAsync()
            $process.WaitForExit()
            $said = ($stdout.Result + ' ' + $stderr.Result).Trim()
            if ($process.ExitCode -eq 0 -and $said -match 'Good "cxt-release" signature') {
                return @{ Status = 'verified'; Detail = "$keygen`: $said" }
            }
            if ($said -match 'unknown option|illegal option|usage:') {
                $cannot += "$keygen cannot verify signatures"
                $verifies = $false
                break
            }
            $detail = "$keygen`: $said"
        }
        if ($verifies) { return @{ Status = 'failed'; Detail = $detail } }
    }
    if ($cannot.Count -eq 0) { $cannot = @('there is no ssh-keygen on PATH, nor in Git for Windows') }
    return @{ Status = 'unsupported'; Detail = ($cannot -join '; ') }
}

# Test-CxtZipEntries NAMES refuses unless NAMES, a zip's entry names, are
# exactly cxt.exe, LICENSE, NOTICE and THIRD_PARTY_NOTICES.md, each once:
# no folder, no path, no other name.
function Test-CxtZipEntries([string[]] $Names, [string] $Asset) {
    $expected = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')
    if ($Names.Count -ne $expected.Count -or (Compare-Object -CaseSensitive $Names $expected)) {
        throw "$Asset holds $($Names -join ', '), not exactly $($expected -join ', '). Nothing was installed."
    }
}

function New-CxtToken { [Guid]::NewGuid().ToString('N').Substring(0, 12) }

# Move-CxtHeld moves a file, trying again for up to 2 seconds while another
# program holds it for a moment, as an antivirus scan may.
function Move-CxtHeld([string] $From, [string] $To) {
    $deadline = (Get-Date).AddSeconds(2)
    while ($true) {
        try {
            [IO.File]::Move($From, $To)
            return
        } catch [IO.IOException], [UnauthorizedAccessException] {
            if ((Get-Date) -gt $deadline) { throw }
            Start-Sleep -Milliseconds 100
        }
    }
}

# Install-CxtProgram NEXT TARGET moves NEXT to TARGET. A cxt.exe there, which
# may be running, is moved aside first (a running program can be renamed,
# not overwritten) and put back when NEXT cannot be moved in. It returns
# the name the old program was moved to, or nothing.
function Install-CxtProgram([string] $Next, [string] $Target) {
    $old = $null
    if (Test-Path -LiteralPath $Target) {
        $old = Join-Path (Split-Path -Parent $Target) ('.cxt-old-' + (New-CxtToken) + '.exe')
        Move-CxtHeld $Target $old
    }
    try {
        Move-CxtHeld $Next $Target
    } catch {
        if ($old) { Move-CxtHeld $old $Target }
        throw
    }
    return $old
}

# Test-CxtWritableByOthers DIR: whether Everyone, Authenticated Users or Users
# may write into DIR.
function Test-CxtWritableByOthers([string] $Dir) {
    $others = @('S-1-1-0', 'S-1-5-11', 'S-1-5-32-545')
    $write = [int]([Security.AccessControl.FileSystemRights]::WriteData -bor [Security.AccessControl.FileSystemRights]::AppendData)
    foreach ($rule in (Get-Acl -LiteralPath $Dir).Access) {
        if ($rule.AccessControlType -ne 'Allow' -or ([int]$rule.FileSystemRights -band $write) -eq 0) { continue }
        try { $sid = $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } catch { continue }
        if ($others -contains $sid) { return $true }
    }
    return $false
}

# Save-CxtDownload URI FILE [-Optional] downloads URI into FILE and returns
# $true. A request that got no answer (the connection was closed, reset or
# timed out) or got a server error (5xx) is made again, three tries in all,
# so that one dropped connection does not stop an install. With -Optional, a
# file the release does not have (404) is $false. Any other answer, and a
# request that has no answer after the last try, throws: a file that could
# not be read is never taken for one the release does not have. Request
# makes one request and Wait is the seconds before the second try (twice
# that before the third); the tests give their own.
function Save-CxtDownload {
    param(
        [string] $Uri,
        [string] $File,
        [switch] $Optional,
        [scriptblock] $Request = { param($Uri, $File) Invoke-WebRequest -UseBasicParsing -Uri $Uri -OutFile $File },
        [int] $Tries = 3,
        [int] $Wait = 2
    )
    for ($try = 1; ; $try++) {
        try {
            & $Request $Uri $File
            return $true
        } catch {
            $failure = $_
            # Windows PowerShell 5.1 and PowerShell 7 both give the answer, if
            # there was one, as Response.StatusCode; there is none when the
            # connection failed.
            $status = 0
            try { $status = [int]$failure.Exception.Response.StatusCode } catch { $status = 0 }
            if ($Optional -and $status -eq 404) { return $false }
            if (($status -gt 0 -and $status -lt 500) -or $try -ge $Tries) { throw $failure }
            Write-Host "-> $($Uri.Substring($Uri.LastIndexOf('/') + 1)): $($failure.Exception.Message) Trying again."
            Start-Sleep -Seconds ($Wait * $try)
        }
    }
}

function Install-Cxt {
    Set-StrictMode -Version 3.0
    $ErrorActionPreference = 'Stop'
    # Windows PowerShell 5.1 downloads slowly while it draws a progress bar.
    $ProgressPreference = 'SilentlyContinue'
    # Windows PowerShell 5.1 may not offer TLS 1.2, which GitHub needs, by
    # itself: add it.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    # --- what to install ---------------------------------------------------
    $testing = $env:CXT_INSTALL_TEST -eq '1'
    $repo = $env:CXT_REPO
    if (-not $repo) { $repo = 'wnsdy95/cxthub' }
    if ($repo -cnotmatch '^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+\z') {
        throw "CXT_REPO must be owner/repository, not '$repo'"
    }
    $wantSha = $env:CXT_SHA256
    if ($wantSha -and $wantSha -cnotmatch '^[0-9a-f]{64}\z') {
        throw "CXT_SHA256 must be the 64 lower-case hex digits of the program's sha256"
    }
    $version = $env:CXT_VERSION
    if ($version -and $version -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\z') {
        throw "CXT_VERSION must be a release tag such as v0.4.0, not '$version'"
    }
    $assetDir = $null
    $signers = $null
    if ($testing) {
        $assetDir = $env:CXT_ASSET_DIR
        $signers = $env:CXT_ALLOWED_SIGNERS
        if ($assetDir -and -not $version) { throw 'CXT_ASSET_DIR needs CXT_VERSION' }
    }
    if (-not $version) {
        # The latest release, as cxt itself finds it: the tag that
        # github.com/<repo>/releases/latest redirects to.
        Add-Type -AssemblyName System.Net.Http
        $handler = New-Object System.Net.Http.HttpClientHandler
        $handler.AllowAutoRedirect = $false
        $client = New-Object System.Net.Http.HttpClient($handler)
        try {
            $response = $client.GetAsync("https://github.com/$repo/releases/latest").GetAwaiter().GetResult()
            $location = [string]$response.Headers.Location
        } finally {
            $client.Dispose()
        }
        $version = Get-CxtLatestTag $location
    }
    $number = $version.Substring(1)
    $base = "https://github.com/$repo/releases/download/$version"

    # The architecture of Windows itself, also when this PowerShell runs
    # emulated or as a 32-bit program.
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) {
        try {
            $arch = (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment' -Name PROCESSOR_ARCHITECTURE).PROCESSOR_ARCHITECTURE
        } catch {
            $arch = $null
        }
    }
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "cxt is built for 64-bit Windows on x64 or Arm, not for $arch" }
    }
    # Windows 11 (build 22000 and later) on Arm runs x64 programs too;
    # Windows 10 on Arm does not.
    $build = 0
    try {
        $build = [int](Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -Name CurrentBuildNumber).CurrentBuildNumber
    } catch {
        $build = 0
    }

    # --- where to install it -------------------------------------------------
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $elevated = (New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if ($env:CXT_INSTALL_DIR) {
        if ($env:CXT_INSTALL_DIR.Contains(';')) { throw "CXT_INSTALL_DIR must not hold ';', which separates the folders of PATH" }
        $dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($env:CXT_INSTALL_DIR)
    } elseif ($elevated) {
        # Files an administrator's PowerShell writes belong to the
        # Administrators group, and cxt run by the user could then not
        # replace them.
        throw 'This PowerShell runs as administrator. Run the install in a PowerShell that does not, or set CXT_INSTALL_DIR to the folder to install into.'
    } else {
        $dir = Join-Path $env:LOCALAPPDATA 'Programs\cxt'
    }
    New-Item -ItemType Directory -Path $dir -Force | Out-Null
    $target = Join-Path $dir 'cxt.exe'
    if ($elevated -and (Test-CxtWritableByOthers $dir)) {
        Write-Warning "$dir is writable by other users of this computer, who could then replace the cxt.exe an administrator runs."
    }

    # An install that stopped between its two renames left no cxt.exe; put
    # the program it moved aside back first.
    if (-not (Test-Path -LiteralPath $target)) {
        $orphan = Get-ChildItem -LiteralPath $dir -Filter '.cxt-old-*.exe' -Force -File |
            Sort-Object LastWriteTime -Descending | Select-Object -First 1
        if ($orphan) {
            Move-CxtHeld $orphan.FullName $target
            Write-Host "-> Put $($orphan.Name) back as cxt.exe; an earlier install stopped halfway"
        }
    }

    # --- download and check --------------------------------------------------
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('cxt-install-' + (New-CxtToken))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    $next = Join-Path $dir ('.cxt-next-' + (New-CxtToken) + '.exe')
    try {
        # Get-Asset NAME [-Optional] downloads a file of the release into
        # $tmp; with -Optional, a file the release does not have is $null.
        function Get-Asset([string] $Name, [switch] $Optional) {
            $to = Join-Path $tmp $Name
            if ($assetDir) {
                $from = Join-Path $assetDir $Name
                if (Test-Path -LiteralPath $from) { Copy-Item -LiteralPath $from -Destination $to; return $to }
                if ($Optional) { return $null }
                throw "cannot download $Name of release $version of ${repo}: it is not there"
            }
            try {
                if (-not (Save-CxtDownload "$base/$Name" $to -Optional:$Optional)) { return $null }
            } catch {
                throw "cannot download $Name of release $version of ${repo}: $($_.Exception.Message)"
            }
            return $to
        }

        # The signed statement says which zip and which cxt.exe this release
        # has for this computer.
        Write-Host "-> Checking the signed statement of $version"
        $statement = Get-Asset 'cxt-release-2.txt' -Optional
        $chosen = $null
        if ($statement) {
            # The files Test-CxtSignature reads, all in $tmp.
            $signatures = @(@('cxt-release-2.txt.sig', 'cxt-release-2.txt.bridge.sig') | Where-Object { Get-Asset $_ -Optional })
            $signersFile = Join-Path $tmp 'allowed_signers'
            if ($signers) {
                Copy-Item -LiteralPath $signers -Destination $signersFile
            } else {
                [IO.File]::WriteAllText($signersFile, ((Get-CxtReleaseSigners) -replace "`r", ''))
            }
            $check = @{ Status = 'failed'; Detail = 'the release has no signature of cxt-release-2.txt' }
            if ($signatures.Count -gt 0) { $check = Test-CxtSignature $tmp $signatures @(Get-CxtKeygens) }
            if ($check.Status -eq 'failed') {
                throw "cxt-release-2.txt of $version is not signed by a cxt release key ($($check.Detail)). Nothing was installed. Do not install this release; SECURITY.md says what to do."
            }
            if ($check.Status -eq 'verified') {
                $platforms = Read-CxtStatement ([IO.File]::ReadAllBytes($statement)) $number
                $chosen = $platforms["windows_$arch"]
                if (-not $chosen -and $arch -eq 'arm64') {
                    if ($build -lt 22000) {
                        throw "release $version has no program for Windows on Arm, and Windows 10 on Arm does not run its x64 program"
                    }
                    Write-Host "-> Release $version has no Arm program; installing the x64 one, which Windows 11 on Arm runs too"
                    $chosen = $platforms['windows_amd64']
                }
                if (-not $chosen) { throw "release $version of $repo has no program for Windows" }
                Write-Host '-> The statement is signed by a cxt release key'
            } elseif (-not $wantSha) {
                throw "this computer cannot verify the signature of the release ($($check.Detail)). That takes the ssh-keygen of OpenSSH 8.1 or later, which Git for Windows (cxt needs it) and Windows' OpenSSH Client (Settings, System, Optional features) have. Or set CXT_SHA256 to the sha256 of cxt.exe from a statement you checked by hand (SECURITY.md, Checking a release by hand). Nothing was installed."
            } else {
                Write-Warning "this computer cannot verify the signature of the release ($($check.Detail)); installing only the cxt.exe whose sha256 is CXT_SHA256."
            }
        } elseif (-not $wantSha) {
            throw "release $version of $repo has no signed statement cxt-release-2.txt, so it has no cxt for Windows. Nothing was installed."
        }

        if ($chosen) {
            $asset = $chosen.Archive
            $zipSha = $chosen.ArchiveSha256
            $programSha = $chosen.ProgramSha256
            if ($wantSha -and $wantSha -cne $programSha) {
                throw "the signed statement gives cxt.exe of $version the sha256 $programSha, not CXT_SHA256 $wantSha. Nothing was installed."
            }
        } else {
            # Unsigned for this computer: checksums.txt for the download,
            # CXT_SHA256 for the program.
            $sums = Get-Asset 'checksums.txt'
            $listed = @{}
            foreach ($line in [IO.File]::ReadAllLines($sums)) {
                if ($line -cmatch '^([0-9a-f]{64})  (\S+)\z') {
                    if ($listed.ContainsKey($Matches[2])) { throw "checksums.txt lists $($Matches[2]) twice" }
                    $listed[$Matches[2]] = $Matches[1]
                }
            }
            $asset = "cxt_windows_$arch.zip"
            if ($arch -eq 'arm64' -and -not $listed.ContainsKey($asset) -and $build -ge 22000) { $asset = 'cxt_windows_amd64.zip' }
            if (-not $listed.ContainsKey($asset)) { throw "checksums.txt of release $version lists no $asset. Nothing was installed." }
            $zipSha = $listed[$asset]
            $programSha = $wantSha
        }

        Write-Host "-> Downloading $asset"
        $zip = Get-Asset $asset
        $gotSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
        if ($gotSha -cne $zipSha) {
            throw "$asset has sha256 $gotSha, but the release says $zipSha. Nothing was installed."
        }

        # Exactly cxt.exe and the three files, at the top, each once. Only
        # cxt.exe is taken, into the install folder, so that the renames
        # below stay on one drive.
        Add-Type -AssemblyName System.IO.Compression
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($zip)
        try {
            Test-CxtZipEntries @($archive.Entries | ForEach-Object { $_.FullName }) $asset
            $entry = @($archive.Entries | Where-Object { $_.FullName -ceq 'cxt.exe' })[0]
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $next)
        } finally {
            $archive.Dispose()
        }
        $gotSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $next).Hash.ToLowerInvariant()
        if ($gotSha -cne $programSha) {
            throw "cxt.exe in $asset has sha256 $gotSha, not $programSha. Nothing was installed."
        }

        # The new program must start here before it replaces anything: this
        # is where Microsoft Defender or Smart App Control would stop it.
        $savedAutoUpdate = $env:CXT_AUTO_UPDATE
        $env:CXT_AUTO_UPDATE = 'off'
        try {
            $printed = (& $next version | Out-String).Trim()
            $status = $LASTEXITCODE
        } catch {
            throw "Windows did not start the new cxt.exe ($($_.Exception.Message)). Nothing was replaced."
        } finally {
            $env:CXT_AUTO_UPDATE = $savedAutoUpdate
        }
        $wantPrinted = "cxt $number"
        if ($status -ne 0 -or $printed -cne $wantPrinted) {
            throw "the new cxt.exe printed '$printed' (exit $status), not '$wantPrinted'. Nothing was replaced."
        }

        [void](Install-CxtProgram $next $target)
    } finally {
        if (Test-Path -LiteralPath $next) { Remove-Item -LiteralPath $next -Force -ErrorAction SilentlyContinue }
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }
    Write-Host "Installed: $target ($wantPrinted)"

    # Everything below only tidies up and tells: cxt is installed, so a
    # failure here is a warning, not an error.
    try {
        # What earlier installs moved aside goes once it no longer runs.
        foreach ($leftover in @(Get-ChildItem -LiteralPath $dir -Filter '.cxt-old-*.exe' -Force -File)) {
            try {
                Remove-Item -LiteralPath $leftover.FullName -Force
            } catch {
                $leftover.Attributes = $leftover.Attributes -bor [IO.FileAttributes]::Hidden
                Write-Host "-> $($leftover.Name) still runs; the next install removes it"
            }
        }
    } catch {
        Write-Warning "could not remove the programs earlier installs moved aside: $($_.Exception.Message)"
    }

    try {
        # The user's Path is usually REG_EXPAND_SZ with %VARIABLES%; it is
        # read and written as it is, without expanding them.
        $environment = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
        try {
            $userPath = [string]$environment.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
            if ($environment.GetValueNames() -contains 'Path') { $kind = $environment.GetValueKind('Path') }
            $entries = @($userPath -split ';' | Where-Object { $_ })
            $listedAlready = @($entries | Where-Object {
                    [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -ieq $dir.TrimEnd('\')
                }).Count -gt 0
            if (-not $listedAlready) {
                $environment.SetValue('Path', (($entries + $dir) -join ';'), $kind)
            }
        } finally {
            $environment.Close()
        }
        if ($listedAlready) {
            Write-Host "$dir is already on your PATH"
        } else {
            # Tell running programs that the environment changed, as setting a
            # user variable through .NET does.
            [Environment]::SetEnvironmentVariable('CXT_INSTALL_PATH_CHANGED', '1', 'User')
            [Environment]::SetEnvironmentVariable('CXT_INSTALL_PATH_CHANGED', $null, 'User')
            Write-Host "Added $dir to your PATH. Open a new terminal, and restart Claude Code and your editor, so that they find cxt."
        }
    } catch {
        Write-Warning "could not add $dir to your PATH ($($_.Exception.Message)); add it yourself."
    }
    try {
        if (@($env:Path -split ';' | Where-Object { $_.TrimEnd('\') -ieq $dir.TrimEnd('\') }).Count -eq 0) {
            $env:Path = "$env:Path;$dir"
        }
        # Another cxt.exe that comes first on PATH would run instead of this
        # one. An entry that names no folder, as a drive that is gone, is
        # skipped.
        foreach ($entry in @($env:Path -split ';' | Where-Object { $_ })) {
            try {
                $candidate = [IO.Path]::Combine([Environment]::ExpandEnvironmentVariables($entry), 'cxt.exe')
                if (-not (Test-Path -LiteralPath $candidate -PathType Leaf)) { continue }
                if ([IO.Path]::GetFullPath($candidate) -ine $target) {
                    Write-Warning "$candidate comes before $dir on PATH, so ``cxt`` runs that file, not the one just installed. Remove it, or put $dir first on PATH."
                }
                break
            } catch {
                continue
            }
        }
        if (-not (Get-Command sqlite3 -CommandType Application -ErrorAction SilentlyContinue)) {
            Write-Host 'cxt reads Codex sessions with the sqlite3 program, which is not on PATH. If you use Codex, install it: winget install SQLite.SQLite'
        }
    } catch {
        Write-Warning "could not check PATH: $($_.Exception.Message)"
    }
    Write-Host 'To update cxt, run: cxt update'
    Write-Host 'Next step: from a code repository, run cxt setup https://cxthub.io/<owner>/<repository>'
}

Install-Cxt
