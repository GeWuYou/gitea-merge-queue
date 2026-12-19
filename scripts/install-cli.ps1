# Native MergeRail CLI installer for Windows PowerShell (5.1+ / 7+).
# Usage:
#   irm https://raw.githubusercontent.com/GeWuYou/mergerail/main/scripts/install-cli.ps1 | iex
# Environment overrides:
#   MERGERAIL_REPO        GitHub owner/repo (default: GeWuYou/mergerail)
#   MERGERAIL_VERSION     Release tag (e.g. v0.10.0) or "latest" (default: latest)
#   MERGERAIL_INSTALL_DIR Installation directory (default: %LOCALAPPDATA%\Programs\mergerail)
#   GITHUB_TOKEN / GH_TOKEN Optional token to avoid GitHub API rate limits

$ErrorActionPreference = 'Stop'

$Repo = if ($env:MERGERAIL_REPO) { $env:MERGERAIL_REPO } else { 'GeWuYou/mergerail' }
$RequestedVersion = if ($env:MERGERAIL_VERSION) { $env:MERGERAIL_VERSION } else { 'latest' }
$InstallDir = if ($env:MERGERAIL_INSTALL_DIR) { $env:MERGERAIL_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\mergerail' }
$Token = if ($env:GITHUB_TOKEN) { $env:GITHUB_TOKEN } elseif ($env:GH_TOKEN) { $env:GH_TOKEN } else { '' }

$Headers = @{ 'User-Agent' = 'mergerail-installer' }
if ($Token) {
    $Headers['Authorization'] = "Bearer $Token"
}

if ($RequestedVersion -eq 'latest') {
    $Release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers $Headers
    $Tag = $Release.tag_name
    if (-not $Tag) {
        throw "Could not determine latest release tag from $Repo."
    }
} else {
    $Tag = if ($RequestedVersion.StartsWith('v')) { $RequestedVersion } else { "v$RequestedVersion" }
}

$Arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
if ($Arch -eq 'x64') { $GoArch = 'amd64' } else { throw "Unsupported Windows architecture '$Arch' (currently published: amd64)." }

$Asset = "mergerail_${Tag}_windows_${GoArch}.zip"
$BaseDownload = "https://github.com/$Repo/releases/download/$Tag"

$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("mergerail-install-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $TempDir -Force | Out-Null

try {
    Write-Host "Installing mergerail $Tag (windows/$GoArch) from $Repo..."
    $SumsPath = Join-Path $TempDir 'SHA256SUMS.txt'
    $ArchivePath = Join-Path $TempDir $Asset

    Invoke-WebRequest -Uri "$BaseDownload/SHA256SUMS.txt" -Headers $Headers -OutFile $SumsPath -UseBasicParsing
    $ExpectedSha = ''
    foreach ($Line in (Get-Content -Path $SumsPath)) {
        $Parts = ($Line.Trim() -split '\s+', 2)
        if ($Parts.Length -eq 2) {
            $Name = $Parts[1].TrimStart('*').TrimStart('./')
            if ($Name -eq $Asset) {
                $ExpectedSha = $Parts[0].ToLowerInvariant()
                break
            }
        }
    }
    if (-not $ExpectedSha) {
        throw "SHA256SUMS.txt for $Tag does not contain $Asset."
    }

    Invoke-WebRequest -Uri "$BaseDownload/$Asset" -Headers $Headers -OutFile $ArchivePath -UseBasicParsing
    $ActualSha = (Get-FileHash -Path $ArchivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($ActualSha -ne $ExpectedSha) {
        throw "SHA-256 mismatch for $Asset (expected $ExpectedSha, got $ActualSha)."
    }

    $ExtractDir = Join-Path $TempDir 'extract'
    Expand-Archive -Path $ArchivePath -DestinationPath $ExtractDir -Force
    $ExtractedExe = Join-Path $ExtractDir 'mergerail.exe'
    if (-not (Test-Path $ExtractedExe)) {
        throw "Archive $Asset did not contain mergerail.exe."
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $TargetExe = Join-Path $InstallDir 'mergerail.exe'
    $BackupExe = "$TargetExe.old"
    if (Test-Path $BackupExe) { Remove-Item $BackupExe -Force -ErrorAction SilentlyContinue }
    if (Test-Path $TargetExe) { Move-Item -Path $TargetExe -Destination $BackupExe -Force }
    try {
        Move-Item -Path $ExtractedExe -Destination $TargetExe -Force
    } catch {
        if (Test-Path $BackupExe) { Move-Item -Path $BackupExe -Destination $TargetExe -Force }
        throw
    }
    if (Test-Path $BackupExe) { Remove-Item $BackupExe -Force -ErrorAction SilentlyContinue }

    $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $Entries = if ($UserPath) { $UserPath -split ';' | Where-Object { $_ } } else { @() }
    if ($Entries -notcontains $InstallDir) {
        $NewPath = (@($Entries) + $InstallDir) -join ';'
        [Environment]::SetEnvironmentVariable('Path', $NewPath, 'User')
        $env:Path = "$InstallDir;$env:Path"
        Write-Host "Added $InstallDir to your user PATH (reopen terminal if needed)."
    }

    Write-Host "Installed: $TargetExe"
    & $TargetExe version
    Write-Host ""
    Write-Host "Next steps:"
    Write-Host '  mergerail auth login --url "https://your-mergerail-host"'
    Write-Host '  mergerail update --check'
} finally {
    Remove-Item -Path $TempDir -Recurse -Force -ErrorAction SilentlyContinue
}
