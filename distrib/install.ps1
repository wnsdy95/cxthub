# cxt installation script for Windows - https://github.com/wnsdy95/cxthub
#
#   irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex
#
# Installs the cxt program for Windows 10 and 11 (x64 or Arm) from a GitHub
# Release, checks it, and puts its folder on the user's PATH. It runs in
# Windows PowerShell 5.1 and in PowerShell 7. Running it again updates cxt.
#
# Environment variables:
#   CXT_VERSION=vX.Y.Z      the release to install (default: the latest)
#   CXT_SHA256=<sha256>     the sha256 cxt.exe must have; nothing else is
#                           installed
#   CXT_INSTALL_DIR=<dir>   where to install (default:
#                           %LOCALAPPDATA%\Programs\cxt)
#   CXT_REPO=<owner/repo>   the repository whose releases to read
#   CXT_ASSET_DIR=<dir>     for tests only: read the release's files from
#                           this folder instead of GitHub (needs CXT_VERSION)
#
# checksums.txt comes from the same release as the archive, so on its own it
# only shows that the download is complete. CXT_SHA256 pins the program
# itself: the signed release statement cxt-release-2.txt lists it
# (SECURITY.md says how to check that by hand), and the line the release
# notes print for each Windows platform sets it.
#
# Every step is in one function that the last line calls, so a download cut
# short runs nothing. It never exits the PowerShell it runs in: a failure is
# an error, after which nothing was replaced.

function Install-Cxt {
    Set-StrictMode -Version 3.0
    $ErrorActionPreference = 'Stop'
    # Windows PowerShell 5.1 downloads slowly while it draws a progress bar.
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $expectedEntries = @('cxt.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')

    # --- what to install ---------------------------------------------------
    $repo = $env:CXT_REPO
    if (-not $repo) { $repo = 'wnsdy95/cxthub' }
    if ($repo -cnotmatch '^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$') {
        throw "CXT_REPO must be owner/repository, not '$repo'"
    }
    $wantSha = $env:CXT_SHA256
    if ($wantSha -and $wantSha -cnotmatch '^[0-9a-f]{64}$') {
        throw "CXT_SHA256 must be the 64 lower-case hex digits of the program's sha256"
    }
    $version = $env:CXT_VERSION
    if ($version -and $version -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') {
        throw "CXT_VERSION must be a release tag such as v0.4.0, not '$version'"
    }
    $assetDir = $env:CXT_ASSET_DIR
    if ($assetDir -and -not $version) {
        throw 'CXT_ASSET_DIR needs CXT_VERSION'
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
        if ($location -cnotmatch '/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$') {
            throw "cannot find the latest release of $repo (github.com answered '$location')"
        }
        $version = $Matches[1]
    }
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

    # --- where to install it -------------------------------------------------
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $elevated = (New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if ($env:CXT_INSTALL_DIR) {
        $dir = [IO.Path]::GetFullPath($env:CXT_INSTALL_DIR)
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

    function New-Token { [Guid]::NewGuid().ToString('N').Substring(0, 12) }

    # Move-Held moves a file, trying again for up to 2 seconds while another
    # program holds it for a moment, as an antivirus scan may.
    function Move-Held([string] $From, [string] $To) {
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

    # An install that stopped between its two renames left no cxt.exe; put
    # the program it moved aside back first.
    if (-not (Test-Path -LiteralPath $target)) {
        $orphan = Get-ChildItem -LiteralPath $dir -Filter '.cxt-old-*.exe' -Force -File |
            Sort-Object LastWriteTime -Descending | Select-Object -First 1
        if ($orphan) {
            Move-Held $orphan.FullName $target
            Write-Host "-> Put $($orphan.Name) back as cxt.exe; an earlier install stopped halfway"
        }
    }

    # --- download and check --------------------------------------------------
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('cxt-install-' + (New-Token))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    $next = Join-Path $dir ('.cxt-next-' + (New-Token) + '.exe')
    try {
        function Get-Asset([string] $Name) {
            $to = Join-Path $tmp $Name
            try {
                if ($assetDir) {
                    Copy-Item -LiteralPath (Join-Path $assetDir $Name) -Destination $to
                } else {
                    Invoke-WebRequest -UseBasicParsing -Uri "$base/$Name" -OutFile $to
                }
            } catch {
                throw "cannot download $Name of release $version of $repo`: $($_.Exception.Message)"
            }
            return $to
        }

        Write-Host "-> Reading checksums.txt of $version"
        $sums = Get-Asset 'checksums.txt'
        $listed = @{}
        foreach ($line in [IO.File]::ReadAllLines($sums)) {
            if ($line -cmatch '^([0-9a-f]{64})  (\S+)$') {
                if ($listed.ContainsKey($Matches[2])) { throw "checksums.txt lists $($Matches[2]) twice" }
                $listed[$Matches[2]] = $Matches[1]
            }
        }
        # Windows on Arm runs the x64 program too, when a release has no
        # Arm one.
        $asset = "cxt_windows_$arch.zip"
        if ($arch -eq 'arm64' -and -not $listed.ContainsKey($asset)) {
            Write-Host "-> Release $version has no Arm program; installing the x64 one, which Windows on Arm runs too"
            $asset = 'cxt_windows_amd64.zip'
        }
        if (-not $listed.ContainsKey($asset)) {
            throw "release $version of $repo has no ${asset}, so it has no cxt for Windows"
        }

        Write-Host "-> Downloading $asset"
        $zip = Get-Asset $asset
        $gotSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
        if ($gotSha -cne $listed[$asset]) {
            throw "$asset has sha256 $gotSha, but checksums.txt says $($listed[$asset]). Nothing was installed."
        }

        # Exactly cxt.exe and the three files, at the top, each once. Only
        # cxt.exe is taken, into the install folder, so that the renames
        # below stay on one drive.
        Add-Type -AssemblyName System.IO.Compression
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($zip)
        try {
            $names = @($archive.Entries | ForEach-Object { $_.FullName })
            if ($names.Count -ne $expectedEntries.Count -or (Compare-Object -CaseSensitive $names $expectedEntries)) {
                throw "$asset holds $($names -join ', '), not exactly $($expectedEntries -join ', '). Nothing was installed."
            }
            $entry = @($archive.Entries | Where-Object { $_.FullName -ceq 'cxt.exe' })[0]
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $next)
        } finally {
            $archive.Dispose()
        }

        $programSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $next).Hash.ToLowerInvariant()
        if ($wantSha) {
            if ($programSha -cne $wantSha) {
                throw "cxt.exe in $asset has sha256 $programSha, not CXT_SHA256 $wantSha. Nothing was installed."
            }
            Write-Host '-> The program''s sha256 is CXT_SHA256'
        }

        # The new program must start here before it replaces anything: this
        # is where Defender, SmartScreen or Smart App Control would stop it.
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
        $wantPrinted = 'cxt ' + $version.Substring(1)
        if ($status -ne 0 -or $printed -cne $wantPrinted) {
            throw "the new cxt.exe printed '$printed' (exit $status), not '$wantPrinted'. Nothing was replaced."
        }

        # --- replace -----------------------------------------------------------
        # A running cxt.exe can be renamed but not overwritten: move it aside,
        # then move the new one in, and put the old one back if that fails.
        $old = $null
        if (Test-Path -LiteralPath $target) {
            $old = Join-Path $dir ('.cxt-old-' + (New-Token) + '.exe')
            Move-Held $target $old
        }
        try {
            Move-Held $next $target
        } catch {
            if ($old) { Move-Held $old $target }
            throw
        }
    } finally {
        if (Test-Path -LiteralPath $next) { Remove-Item -LiteralPath $next -Force -ErrorAction SilentlyContinue }
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    # What earlier installs moved aside goes once it no longer runs.
    foreach ($leftover in @(Get-ChildItem -LiteralPath $dir -Force -File | Where-Object { $_.Name -like '.cxt-old-*.exe' -or $_.Name -like '.cxt-next-*.exe' })) {
        try {
            Remove-Item -LiteralPath $leftover.FullName -Force
        } catch {
            $leftover.Attributes = $leftover.Attributes -bor [IO.FileAttributes]::Hidden
            Write-Host "-> $($leftover.Name) still runs; the next install removes it"
        }
    }
    Write-Host "Installed: $target ($wantPrinted)"

    # --- PATH ----------------------------------------------------------------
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
    if (@($env:Path -split ';' | Where-Object { $_.TrimEnd('\') -ieq $dir.TrimEnd('\') }).Count -eq 0) {
        $env:Path = "$env:Path;$dir"
    }
    # Another cxt.exe that comes first on PATH would run instead of this one.
    foreach ($entry in @($env:Path -split ';' | Where-Object { $_ })) {
        $candidate = Join-Path ([Environment]::ExpandEnvironmentVariables($entry)) 'cxt.exe'
        if (Test-Path -LiteralPath $candidate -PathType Leaf) {
            if ([IO.Path]::GetFullPath($candidate) -ine $target) {
                Write-Warning "$candidate comes before $dir on PATH, so ``cxt`` runs that file, not the one just installed. Remove it, or put $dir first on PATH."
            }
            break
        }
    }

    if (-not (Get-Command sqlite3 -CommandType Application -ErrorAction SilentlyContinue)) {
        Write-Host 'cxt reads Codex sessions with the sqlite3 program, which is not on PATH. If you use Codex, install it: winget install SQLite.SQLite'
    }
    Write-Host 'To update cxt, run this install command again.'
    Write-Host 'Next step: from a code repository, run cxt setup https://cxthub.io/<owner>/<repository>'
}

Install-Cxt
