#Requires -Version 5.1
[CmdletBinding()]
param(
    [string] $Repo = $env:WEBHOOK_REPO,
    [string] $InstallDir = $env:WEBHOOK_INSTALL_DIR,
    [string] $Version = $env:WEBHOOK_VERSION,
    [string] $BinaryName = $env:WEBHOOK_BINARY_NAME,
    [string] $Type = $env:WEBHOOK_TYPE
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

if ([string]::IsNullOrWhiteSpace($Repo)) { $Repo = "xtulnx/webhook" }
if ([string]::IsNullOrWhiteSpace($InstallDir)) { $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\webhook" }
if ([string]::IsNullOrWhiteSpace($Version)) { $Version = "latest" }
if ([string]::IsNullOrWhiteSpace($BinaryName)) { $BinaryName = "webhook.exe" }
if ($Repo -notmatch '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$') { throw "Repo must be owner/repo" }
if ($BinaryName -notmatch '^[A-Za-z0-9][A-Za-z0-9._-]*$') { throw "BinaryName must be a filename starting with a letter or number" }
if ($Type -and $Type -cnotmatch '^(full|webhook|hub|agent)$') { throw "Type must be full, webhook, hub or agent" }
if (-not $BinaryName.EndsWith(".exe", [StringComparison]::OrdinalIgnoreCase)) { $BinaryName += ".exe" }
$InstallDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($InstallDir)

# PROCESSOR_ARCHITEW6432 identifies the native OS when using 32-bit PowerShell.
$Architecture = $env:PROCESSOR_ARCHITEW6432
if ([string]::IsNullOrWhiteSpace($Architecture)) { $Architecture = $env:PROCESSOR_ARCHITECTURE }
switch ($Architecture) {
    "AMD64" { $Arch = "amd64" }
    "ARM64" { $Arch = "arm64" }
    "x86" { $Arch = "386" }
    default { throw "Unsupported architecture: $Architecture" }
}

function Get-Download([string] $Uri, [string] $OutFile) {
    for ($Attempt = 1; $Attempt -le 3; $Attempt++) {
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $Uri -OutFile $OutFile -TimeoutSec 300
            return
        } catch {
            if ($Attempt -eq 3) { throw "Failed to download $Uri. $($_.Exception.Message)" }
            Start-Sleep -Seconds $Attempt
        }
    }
}

function Get-ArchiveSha256([string] $Archive) {
    # Use .NET directly: script-based cmdlets may be unavailable when Windows
    # PowerShell inherits a PSModulePath configured for PowerShell 7.
    $Hasher = [Security.Cryptography.SHA256]::Create()
    $Stream = $null
    try {
        $Stream = [IO.File]::OpenRead($Archive)
        return [BitConverter]::ToString($Hasher.ComputeHash($Stream)).Replace("-", "")
    } finally {
        if ($Stream) { $Stream.Dispose() }
        $Hasher.Dispose()
    }
}

function Expand-ReleaseZip([string] $Archive, [string] $Destination) {
    try {
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::ExtractToDirectory($Archive, $Destination)
    } catch {
        throw "Failed to extract ZIP archive $Archive. $($_.Exception.Message)"
    }
}

function Invoke-IdentityProbe([string] $Program, [string] $Argument) {
    # Reject malformed files before asking the Windows loader to start them.
    # Loader error dialogs can block Start itself, outside WaitForExit's timeout.
    $Stream = [IO.File]::OpenRead($Program)
    try {
        $Reader = New-Object IO.BinaryReader($Stream)
        if ($Stream.Length -lt 64 -or $Reader.ReadUInt16() -ne 0x5A4D) { throw "Invalid executable header" }
        $Stream.Position = 60
        $PEOffset = $Reader.ReadUInt32()
        if ($PEOffset -lt 64 -or $PEOffset -gt ($Stream.Length - 4)) { throw "Invalid executable header" }
        $Stream.Position = $PEOffset
        if ($Reader.ReadUInt32() -ne 0x00004550) { throw "Invalid executable header" }
    } finally { $Stream.Dispose() }
    $Process = New-Object Diagnostics.Process
    $Process.StartInfo.FileName = $Program
    $Process.StartInfo.Arguments = $Argument
    $Process.StartInfo.UseShellExecute = $false
    $Process.StartInfo.CreateNoWindow = $true
    $Process.StartInfo.RedirectStandardOutput = $true
    $Process.StartInfo.RedirectStandardError = $true
    try {
        if (-not $Process.Start()) { throw "Cannot start identity probe" }
        $Output = $Process.StandardOutput.ReadToEndAsync()
        $Errors = $Process.StandardError.ReadToEndAsync()
        if (-not $Process.WaitForExit(5000)) { $Process.Kill(); throw "Executable identity probe timed out" }
        if (-not $Output.Wait(1000) -or -not $Errors.Wait(1000)) { throw "Executable identity output did not close" }
        if ($Output.Result.Length -gt 65536 -or $Errors.Result.Length -gt 65536) { throw "Executable identity output exceeds limit" }
        return @{ Code = $Process.ExitCode; Output = $Output.Result; Errors = $Errors.Result }
    } finally { $Process.Dispose() }
}

function Get-BuildIdentity([string] $Program) {
    try { $Probe = Invoke-IdentityProbe $Program "-build-info" }
    catch { throw "Cannot read executable build identity" }
    $VersionPattern = 'v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?'
    if ($Probe.Code -ne 0) {
        $FirstError = ($Probe.Errors -split "`n")[0].TrimEnd("`r")
        if ($Probe.Code -ne 2 -or $Probe.Output -ne "" -or $FirstError -cne "flag provided but not defined: -build-info") { throw "Cannot read executable build identity" }
        $Legacy = Invoke-IdentityProbe $Program "-version"
        if ($Legacy.Code -ne 0 -or $Legacy.Output.Trim() -cnotmatch "^webhook version ($VersionPattern)$") { throw "Invalid legacy executable version" }
        return @{ Type = "full"; Version = $Matches[1] }
    }
    # Validate the complete flat protocol and reject duplicate keys before using
    # values; ConvertFrom-Json on Windows PowerShell silently accepts duplicates.
    $Pair = '"(?<key>[A-Za-z]+)"\s*:\s*(?<value>1|"[-A-Za-z0-9_./+]*")'
    if ($Probe.Output -cnotmatch ("^\s*\{\s*" + $Pair + "(\s*,\s*" + $Pair + ")*\s*\}\s*$")) { throw "Invalid executable build identity" }
    $Fields = @{}
    foreach ($Match in [regex]::Matches($Probe.Output, $Pair)) {
        $Key = $Match.Groups["key"].Value
        if (@("schemaVersion", "product", "version", "binaryType", "os", "arch", "repository") -cnotcontains $Key -or $Fields.ContainsKey($Key)) { throw "Invalid executable build identity fields" }
        $Fields[$Key] = $Match.Groups["value"].Value
    }
    if ($Fields.Count -ne 7 -or $Fields.schemaVersion -cne "1" -or $Fields.product -cne '"webhook"' -or
        $Fields.os -cne '"windows"' -or $Fields.arch -cne "`"$Arch`"" -or
        $Fields.binaryType -cnotmatch '^"(full|webhook|hub|agent)"$' -or
        $Fields.version -cnotmatch ("^`"" + $VersionPattern + "`"$") -or
        $Fields.repository -cnotmatch '^"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+"$') { throw "Invalid executable build identity fields" }
    return @{ Type = $Fields.binaryType.Trim('"'); Version = $Fields.version.Trim('"') }
}

$TempDir = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
$Staged = $null
$LockPath = $null
$PreviousTls = [Net.ServicePointManager]::SecurityProtocol
[Net.ServicePointManager]::SecurityProtocol = $PreviousTls -bor [Net.SecurityProtocolType]::Tls12
New-Item -ItemType Directory -Path $TempDir | Out-Null
try {
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $Target = Join-Path $InstallDir $BinaryName
    if (Test-Path -LiteralPath $Target -PathType Container) { throw "Cannot replace target directory $Target" }
    if (Test-Path -LiteralPath $Target) {
        if ((Get-Item -LiteralPath $Target -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Target must not be a symlink; use webhook update for this installation" }
    }
    try {
        $LockFile = [IO.File]::Open(($Target + ".update.lock"), [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
        $LockPath = $Target + ".update.lock"
        $LockFile.Dispose()
    } catch { throw "Another update may be running (update lock exists): $Target.update.lock" }
    if (Test-Path -LiteralPath $Target) {
        $Current = Get-BuildIdentity $Target
        if (-not $Type) { $Type = $Current.Type }
        if ($Type -cne $Current.Type) { throw "Type change requires webhook update apply --type and --force-type-change with migration configuration" }
    } elseif (-not $Type) { $Type = "full" }

    # Pin latest once; a release published during installation cannot mix assets.
    if ($Version -eq "latest") {
        $MetadataPath = Join-Path $TempDir "release.json"
        Get-Download "https://api.github.com/repos/$Repo/releases/latest" $MetadataPath
        $Version = (Get-Content -LiteralPath $MetadataPath -Raw | ConvertFrom-Json).tag_name
    } elseif (-not $Version.StartsWith("v")) {
        $Version = "v$Version"
    }
    if ($Version -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$') { throw "Invalid release version (expected vX.Y.Z)" }

    # Prefer native ZIP extraction; older releases only provided tar.gz.
    $Bundle = "webhook-windows-$Arch"
    if ($Type -cne "full") { $Bundle = "webhook-$Type-windows-$Arch" }
    $Asset = "$Bundle.zip"
    $BaseUrl = "https://github.com/$Repo/releases/download/$Version"
    Write-Host "Downloading $Repo $Version ($Type) for windows/$Arch..."
    $ChecksumsPath = Join-Path $TempDir "checksums.txt"
    Get-Download "$BaseUrl/checksums.txt" $ChecksumsPath
    $Checksums = @(Get-Content -LiteralPath $ChecksumsPath)
    $ZipLines = @($Checksums | Where-Object { $_ -cmatch "\s$([regex]::Escape($Asset))$" })
    if ($ZipLines.Count -eq 0) { $Asset = "$Bundle.tar.gz" }
    $ChecksumLines = @($Checksums | Where-Object { $_ -cmatch "^[0-9a-fA-F]{64}  $([regex]::Escape($Asset))$" })
    if ($ChecksumLines.Count -ne 1) { throw "Expected exactly one checksum for $Asset" }
    $Archive = Join-Path $TempDir $Asset
    Get-Download "$BaseUrl/$Asset" $Archive
    $ExpectedHash = ($ChecksumLines[0] -split "\s+")[0]
    $ActualHash = Get-ArchiveSha256 $Archive
    if ($ActualHash -ne $ExpectedHash) { throw "Checksum mismatch for $Asset" }

    $ExtractDir = Join-Path $TempDir "extracted"
    if ($Asset.EndsWith(".zip")) {
        Expand-ReleaseZip $Archive $ExtractDir
    } else {
        $Tar = Get-Command tar.exe -ErrorAction SilentlyContinue
        if (-not $Tar) { throw "This older release only provides tar.gz; install tar.exe or select a newer release with ZIP assets" }
        New-Item -ItemType Directory -Path $ExtractDir | Out-Null
        & $Tar.Source -xzf $Archive -C $ExtractDir "$Bundle/webhook.exe"
        if ($LASTEXITCODE -ne 0) { throw "Failed to extract $Asset" }
    }
    $Source = Join-Path $TempDir "extracted\$Bundle\webhook.exe"
    if (-not (Test-Path -LiteralPath $Source -PathType Leaf)) { throw "Archive does not contain webhook.exe" }
    $Candidate = Get-BuildIdentity $Source
    if ($Candidate.Type -cne $Type) { throw "Downloaded binary reported an unexpected build type" }
    $ReportedVersion = $Candidate.Version
    if ($ReportedVersion.TrimStart('v') -cne $Version.Substring(1)) { throw "Downloaded binary reported an unexpected version" }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $Target = Join-Path $InstallDir $BinaryName
    $Staged = Join-Path $InstallDir (".$BinaryName.$([Guid]::NewGuid()).tmp")
    Copy-Item -LiteralPath $Source -Destination $Staged
    try {
        if (Test-Path -LiteralPath $Target) {
            # PowerShell converts $null to an empty string for .NET string parameters.
            [IO.File]::Replace($Staged, $Target, [NullString]::Value)
        } else {
            [IO.File]::Move($Staged, $Target)
        }
    } catch {
        throw "Cannot replace $Target. Stop the running webhook service/process and retry. $($_.Exception.Message)"
    }
    $Staged = $null
    Write-Host "Installed webhook version $ReportedVersion ($Type) to $Target"

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $Paths = @($UserPath -split ";" | Where-Object { $_ })
    if ($Paths -notcontains $InstallDir) {
        [Environment]::SetEnvironmentVariable("Path", (($Paths + $InstallDir) -join ";"), "User")
        Write-Host "Added $InstallDir to user PATH. Open a new terminal to use webhook directly."
    }
    if (($env:Path -split ";") -notcontains $InstallDir) { $env:Path += ";$InstallDir" }
    Write-Host "Restart any running webhook service to use the installed version."
} finally {
    [Net.ServicePointManager]::SecurityProtocol = $PreviousTls
    if ($Staged -and (Test-Path -LiteralPath $Staged)) { Remove-Item -LiteralPath $Staged -Force -ErrorAction SilentlyContinue }
    if ($LockPath) { Remove-Item -LiteralPath $LockPath -Force -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath $TempDir -Recurse -Force -ErrorAction SilentlyContinue
}
