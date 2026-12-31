<#
.SYNOPSIS
Installs or upgrades the Theatropolis Agent and patched sing-box on Windows Server (amd64).

.DESCRIPTION
Downloads signed Theatropolis and sing-box-v2ray-api-builds Windows amd64 archives,
verifies RSA-PSS SHA-256 checksum manifest signatures and archive digests, enrolls
the Agent with the Master (when -Token is provided), configures Windows Firewall
program rules, and registers/starts the TheatropolisAgent Windows Service.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Master,

    [string]$Token = '',

    [string]$Version = '',

    [string]$SingBoxVersion = '',

    [string]$InstallDir = $(if ($env:ProgramFiles) { Join-Path $env:ProgramFiles 'Theatropolis' } else { 'C:\Program Files\Theatropolis' }),

    [string]$StateDir = $(if ($env:ProgramData) { Join-Path $env:ProgramData 'Theatropolis\agent' } else { 'C:\ProgramData\Theatropolis\agent' }),

    [string]$CaFile = ''
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Ensure TLS 1.2+ on Windows PowerShell 5.1 (Server 2016/2019/2022).
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072 -bor 12288
} catch {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
}

$ServiceName = 'TheatropolisAgent'
$TheatropolisRepo = 'masterauguste/theatropolis'
$SingBoxRepo = 'masterauguste/sing-box-v2ray-api-builds'

$TheatropolisPublicKeyPem = @'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAwjM8e7oVpp1jdwmpJvzO
4RGSauhfzcVYe4G5eJFgi14B4aaFBtI47KLWhaqR9mQqHum6n93Rx+GykWQLy44s
7cd45BeBU2REExZPaFsmVMVZcz7YtiCrkgx7IpuKWxOWaDXdFFrCOj4Dj5GhKe63
UxrrYeIYYKQcXLnfHkFm3vmVAbgMfwmfZhc7fV6WsleNumvJrGTsvMQpYV6q6Rg/
PSdnjSBryfd4Tnqisa8ddq7E4MSMpkYQ6d48VDGpCp0xMk41yAef65kfvuPz3Shf
xoMYIQdVhTHEDLCKOw2bDb+7axqSOXC++EETPCbu0r0lXTlDtaPErow1VcJMv18h
hxpGzDZWJQeLlwXOrLqMRN1mADGr8v02W1JfW6rRAnJVBP8Amn0fK3f0fNUvSltJ
yrCvAulMOVYoQt7TQUWzBSHFTny7O7U1vVCzqJ8aCaRRwpUvVKgiBEh9EMpzg16X
WZPwbJF9uiw1LFQTdqgFR/MswrS/i2umtOYdf34kfWF/AgMBAAE=
-----END PUBLIC KEY-----
'@

$SingBoxPublicKeyPem = @'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAyfM82BiyFd5HnGrCDVWz
cbNsmNVt4gRudcg+aF4rtZeHQ6a0+NA18MjwWqAxGDyjd1Zbh1RSV/SneSMoQs7r
0JgyTirWp+iqhQFVuSgwSIaC+p8rcLJ/g09wADBOwJJJJK8xlLwiRa1TTlKGS7Q8
f3x/g/1DeD72oIyEwC4Sr06aefv0kjzPQ4NvN4ArCakWeRf1+LNDirWwCFdYTaU7
p4azubUGlopolqPSI5NYHqICSGoi1KOkQWbH8A4dH7u87TbRrd3k9hBy2oTbYZrH
ztukFC5x4iWEnAW94P1CxHWPIL/E4QELSoD/bfm9t4zSsqZAOoHzjqSRkPyMqVOP
EgT8WenoIQV2jJsNYacpG+HdBOHxw7KHlutl1kojuBIXB4+sLRGnZ9KsU6uPZJqA
E8ytHGgU3PKNx/cDrPzElJ/4NXFkEL6xwAVzbJVgLP3Ik53QREvqgL4ifAwH+gQ0
Td2bRXboqG6wtCBLGSk6FM2SJJrAej2vvItY78x75t5tAgMBAAE=
-----END PUBLIC KEY-----
'@

function Assert-Administrator {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'Theatropolis Windows installer must be run from an elevated Administrator PowerShell.'
    }
    if (-not [Environment]::Is64BitOperatingSystem) {
        throw 'Theatropolis Windows Agent requires 64-bit Windows (amd64).'
    }
    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($arch -ne 'AMD64' -and $env:PROCESSOR_ARCHITEW6432 -ne 'AMD64') {
        throw "Unsupported Windows architecture '$arch'; only amd64 is supported."
    }
}

function Read-DerTagAndLength {
    param(
        [byte[]]$Bytes,
        [ref]$Offset,
        [byte]$ExpectedTag
    )
    $pos = $Offset.Value
    if ($pos -ge $Bytes.Length -or $Bytes[$pos] -ne $ExpectedTag) {
        throw "Invalid DER public key structure (expected tag 0x$($ExpectedTag.ToString('X2')))."
    }
    $pos++
    if ($pos -ge $Bytes.Length) {
        throw 'Truncated DER length.'
    }
    $first = $Bytes[$pos]
    $pos++
    if (($first -band 0x80) -eq 0) {
        $length = [int]$first
    } else {
        $octets = $first -band 0x7F
        if ($octets -lt 1 -or $octets -gt 4 -or ($pos + $octets) -gt $Bytes.Length) {
            throw 'Unsupported DER length encoding.'
        }
        $length = 0
        for ($i = 0; $i -lt $octets; $i++) {
            $length = ($length -shl 8) -bor [int]$Bytes[$pos]
            $pos++
        }
    }
    if (($pos + $length) -gt $Bytes.Length) {
        throw 'DER value exceeds buffer length.'
    }
    $Offset.Value = $pos
    return $length
}

function ConvertFrom-RsaSpkiPem {
    param([string]$Pem)
    $body = ($Pem -replace '-----BEGIN PUBLIC KEY-----', '' -replace '-----END PUBLIC KEY-----', '' -replace '\s+', '')
    $der = [Convert]::FromBase64String($body)
    $offset = 0
    $null = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x30
    $algLen = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x30
    $offset += $algLen
    $bitStrLen = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x03
    if ($bitStrLen -lt 1 -or $der[$offset] -ne 0x00) {
        throw 'Invalid RSA BIT STRING in SPKI public key.'
    }
    $offset++
    $null = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x30
    $modLen = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x02
    $modBytes = New-Object byte[] $modLen
    [Array]::Copy($der, $offset, $modBytes, 0, $modLen)
    $offset += $modLen
    while ($modBytes.Length -gt 1 -and $modBytes[0] -eq 0x00) {
        $trimmed = New-Object byte[] ($modBytes.Length - 1)
        [Array]::Copy($modBytes, 1, $trimmed, 0, $trimmed.Length)
        $modBytes = $trimmed
    }
    if ($modBytes.Length -lt 384) {
        throw 'RSA public key is smaller than 3072 bits.'
    }
    $expLen = Read-DerTagAndLength -Bytes $der -Offset ([ref]$offset) -ExpectedTag 0x02
    $expBytes = New-Object byte[] $expLen
    [Array]::Copy($der, $offset, $expBytes, 0, $expLen)
    while ($expBytes.Length -gt 1 -and $expBytes[0] -eq 0x00) {
        $trimmed = New-Object byte[] ($expBytes.Length - 1)
        [Array]::Copy($expBytes, 1, $trimmed, 0, $trimmed.Length)
        $expBytes = $trimmed
    }
    $rsaParams = New-Object System.Security.Cryptography.RSAParameters
    $rsaParams.Modulus = $modBytes
    $rsaParams.Exponent = $expBytes
    return $rsaParams
}

function Assert-RsaPssSignature {
    param(
        [string]$PublicKeyPem,
        [byte[]]$ManifestBytes,
        [byte[]]$SignatureBytes,
        [string]$Label
    )
    $rsaParams = ConvertFrom-RsaSpkiPem -Pem $PublicKeyPem
    $rsa = New-Object System.Security.Cryptography.RSACng
    try {
        $rsa.ImportParameters($rsaParams)
        $ok = $rsa.VerifyData(
            $ManifestBytes,
            $SignatureBytes,
            [System.Security.Cryptography.HashAlgorithmName]::SHA256,
            [System.Security.Cryptography.RSASignaturePadding]::Pss
        )
        if (-not $ok) {
            throw "$Label checksum manifest RSA-PSS signature verification failed."
        }
    } finally {
        $rsa.Dispose()
    }
}

function Get-ChecksumForAsset {
    param(
        [string]$ManifestText,
        [string]$AssetName
    )
    $matched = $null
    foreach ($line in ($ManifestText -split "`r?`n")) {
        $trimmed = $line.Trim()
        if (-not $trimmed) { continue }
        $parts = $trimmed -split '\s+', 2
        if ($parts.Length -ne 2) { continue }
        $digest = $parts[0].ToLowerInvariant()
        $name = $parts[1].TrimStart('*')
        if ($name -eq $AssetName) {
            if ($null -ne $matched) {
                throw "Duplicate checksum entry for $AssetName."
            }
            if ($digest -notmatch '^[0-9a-f]{64}$') {
                throw "Invalid SHA-256 digest for $AssetName."
            }
            $matched = $digest
        }
    }
    if (-not $matched) {
        throw "Checksum manifest does not contain $AssetName."
    }
    return $matched
}

function Assert-FileSha256 {
    param(
        [string]$Path,
        [string]$ExpectedHex,
        [string]$Label
    )
    $actual = (Get-FileHash -Path $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $ExpectedHex.ToLowerInvariant()) {
        throw "$Label SHA-256 mismatch (expected $ExpectedHex, got $actual)."
    }
}

function Invoke-GitHubApi {
    param([string]$Uri)
    $headers = @{
        'Accept'               = 'application/vnd.github+json'
        'X-GitHub-Api-Version' = '2022-11-28'
        'User-Agent'           = 'theatropolis-windows-installer'
    }
    return Invoke-RestMethod -Uri $Uri -Headers $headers -Method Get
}

function Download-File {
    param(
        [string]$Uri,
        [string]$OutFile
    )
    $prevProgress = $ProgressPreference
    $ProgressPreference = 'SilentlyContinue'
    try {
        Invoke-WebRequest -Uri $Uri -OutFile $OutFile -UseBasicParsing -Headers @{ 'User-Agent' = 'theatropolis-windows-installer' }
    } finally {
        $ProgressPreference = $prevProgress
    }
}

function Resolve-TheatropolisRelease {
    param([string]$RequestedVersion)
    if ($RequestedVersion) {
        if ($RequestedVersion -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+([.-][A-Za-z0-9][A-Za-z0-9.-]*)?$') {
            throw "Invalid Theatropolis version '$RequestedVersion'."
        }
        return Invoke-GitHubApi "https://api.github.com/repos/$TheatropolisRepo/releases/tags/$RequestedVersion"
    }
    $releases = Invoke-GitHubApi "https://api.github.com/repos/$TheatropolisRepo/releases?per_page=30"
    foreach ($rel in $releases) {
        if ($rel.draft) { continue }
        $names = @($rel.assets | ForEach-Object { $_.name })
        if (($names -contains 'theatropolis_windows_amd64.zip') -and
            ($names -contains 'checksums.txt') -and
            ($names -contains 'checksums.txt.sig')) {
            return $rel
        }
    }
    throw 'No published Theatropolis release with windows-amd64 binaries was found.'
}

function Resolve-SingBoxRelease {
    param([string]$RequestedVersion)
    $pattern = '^v(?:1\.(?:1[4-9]|[2-9][0-9])|(?:[2-9]|[1-9][0-9]+)\.[0-9]+)\.[0-9]+(?:-rc\.[0-9]+\.theatropolis\.[1-9][0-9]*|-theatropolis\.[1-9][0-9]*)$'
    if ($RequestedVersion) {
        if ($RequestedVersion -notmatch $pattern) {
            throw "Invalid sing-box version '$RequestedVersion'."
        }
        return Invoke-GitHubApi "https://api.github.com/repos/$SingBoxRepo/releases/tags/$RequestedVersion"
    }
    $releases = Invoke-GitHubApi "https://api.github.com/repos/$SingBoxRepo/releases?per_page=30"
    foreach ($rel in $releases) {
        if ($rel.draft) { continue }
        if ($rel.tag_name -notmatch $pattern) { continue }
        $ver = $rel.tag_name.TrimStart('v')
        $assetName = "sing-box-$ver-windows-amd64.zip"
        $names = @($rel.assets | ForEach-Object { $_.name })
        if (($names -contains $assetName) -and
            ($names -contains 'build-manifest.json') -and
            ($names -contains 'checksums.txt') -and
            ($names -contains 'checksums.txt.sig')) {
            return $rel
        }
    }
    throw 'No published sing-box release with windows-amd64 binaries was found.'
}

function Stop-AgentServiceIfPresent {
    $svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($null -eq $svc) {
        return
    }
    if ($svc.Status -ne 'Stopped') {
        Write-Host "Stopping existing $ServiceName service..."
        Stop-Service -Name $ServiceName -Force -ErrorAction Stop
        $svc.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
        Start-Sleep -Milliseconds 300
    }
}

function Set-RestrictedDirectoryAcl {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) {
        New-Item -ItemType Directory -Path $Path -Force | Out-Null
    }
    # Use language-independent well-known SIDs: SYSTEM (S-1-5-18) and Administrators (S-1-5-32-544).
    $icaclsOut = & icacls.exe $Path /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' 2>&1
    if ($LASTEXITCODE -ne 0) {
        throw "Failed to secure state directory ACL ($Path): $icaclsOut"
    }
}

function Ensure-FirewallRules {
    param(
        [string]$SingBoxExe,
        [string]$AgentExe
    )
    if (-not (Get-Command New-NetFirewallRule -ErrorAction SilentlyContinue)) {
        Write-Warning 'NetSecurity PowerShell module not found; please allow sing-box.exe inbound in Windows Firewall manually.'
        return
    }
    $rules = @(
        @{
            DisplayName = 'Theatropolis sing-box (Inbound)'
            Program     = $SingBoxExe
            Protocol    = $null
            LocalPort   = $null
        },
        @{
            DisplayName = 'Theatropolis Agent Latency Probe'
            Program     = $AgentExe
            Protocol    = 'TCP'
            LocalPort   = '20045'
        }
    )
    foreach ($rule in $rules) {
        Get-NetFirewallRule -DisplayName $rule.DisplayName -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
        $params = @{
            DisplayName = $rule.DisplayName
            Direction   = 'Inbound'
            Action      = 'Allow'
            Profile     = 'Any'
            Program     = $rule.Program
            Enabled     = 'True'
        }
        if ($rule.Protocol) { $params['Protocol'] = $rule.Protocol }
        if ($rule.LocalPort) { $params['LocalPort'] = $rule.LocalPort }
        New-NetFirewallRule @params | Out-Null
    }
}

Assert-Administrator

$Master = $Master.Trim()
if (-not $Master -or $Master -notmatch '^.+:[0-9]{1,5}$') {
    throw "Master address '$Master' must be a host:port pair (for example, master.example.com:443)."
}

$identityPath = Join-Path $StateDir 'identity.pem'
if (-not $Token.Trim() -and -not (Test-Path -LiteralPath $identityPath)) {
    throw '-Token is required for initial Agent enrollment.'
}

$tempRoot = Join-Path ([IO.Path]::GetTempPath()) ("theatropolis-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tempRoot -Force | Out-Null

try {
    Write-Host 'Resolving signed Theatropolis and sing-box Windows releases...'
    $theaRelease = Resolve-TheatropolisRelease -RequestedVersion $Version
    $theaTag = [string]$theaRelease.tag_name
    $sbRelease = Resolve-SingBoxRelease -RequestedVersion $SingBoxVersion
    $sbTag = [string]$sbRelease.tag_name
    $sbVer = $sbTag.TrimStart('v')
    Write-Host "Selected Theatropolis $theaTag and sing-box $sbTag (windows/amd64)."

    # --- Download & verify Theatropolis ---
    $theaBase = "https://github.com/$TheatropolisRepo/releases/download/$theaTag"
    $theaChecksumsPath = Join-Path $tempRoot 'theatropolis-checksums.txt'
    $theaSigPath = Join-Path $tempRoot 'theatropolis-checksums.txt.sig'
    $theaArchiveName = 'theatropolis_windows_amd64.zip'
    $theaArchivePath = Join-Path $tempRoot $theaArchiveName

    Download-File "$theaBase/checksums.txt" $theaChecksumsPath
    Download-File "$theaBase/checksums.txt.sig" $theaSigPath
    $theaManifestBytes = [IO.File]::ReadAllBytes($theaChecksumsPath)
    $theaSigBytes = [IO.File]::ReadAllBytes($theaSigPath)
    Assert-RsaPssSignature -PublicKeyPem $TheatropolisPublicKeyPem -ManifestBytes $theaManifestBytes -SignatureBytes $theaSigBytes -Label 'Theatropolis'
    $theaExpectedSha = Get-ChecksumForAsset -ManifestText ([Text.Encoding]::UTF8.GetString($theaManifestBytes)) -AssetName $theaArchiveName

    Write-Host "Downloading $theaArchiveName..."
    Download-File "$theaBase/$theaArchiveName" $theaArchivePath
    Assert-FileSha256 -Path $theaArchivePath -ExpectedHex $theaExpectedSha -Label $theaArchiveName

    # --- Download & verify sing-box ---
    $sbBase = "https://github.com/$SingBoxRepo/releases/download/$sbTag"
    $sbChecksumsPath = Join-Path $tempRoot 'sing-box-checksums.txt'
    $sbSigPath = Join-Path $tempRoot 'sing-box-checksums.txt.sig'
    $sbBuildManifestPath = Join-Path $tempRoot 'build-manifest.json'
    $sbArchiveName = "sing-box-$sbVer-windows-amd64.zip"
    $sbArchivePath = Join-Path $tempRoot $sbArchiveName

    Download-File "$sbBase/checksums.txt" $sbChecksumsPath
    Download-File "$sbBase/checksums.txt.sig" $sbSigPath
    Download-File "$sbBase/build-manifest.json" $sbBuildManifestPath
    $sbManifestBytes = [IO.File]::ReadAllBytes($sbChecksumsPath)
    $sbSigBytes = [IO.File]::ReadAllBytes($sbSigPath)
    Assert-RsaPssSignature -PublicKeyPem $SingBoxPublicKeyPem -ManifestBytes $sbManifestBytes -SignatureBytes $sbSigBytes -Label 'sing-box'
    $sbManifestText = [Text.Encoding]::UTF8.GetString($sbManifestBytes)
    $sbBuildManifestSha = Get-ChecksumForAsset -ManifestText $sbManifestText -AssetName 'build-manifest.json'
    Assert-FileSha256 -Path $sbBuildManifestPath -ExpectedHex $sbBuildManifestSha -Label 'build-manifest.json'

    $buildManifest = Get-Content -LiteralPath $sbBuildManifestPath -Raw | ConvertFrom-Json
    $requiredCaps = @('managed-users-v1', 'anytls-live-users', 'hysteria2-live-users', 'session-revocation-v1', 'traffic-reset-v1')
    foreach ($cap in $requiredCaps) {
        if ($buildManifest.patchset.capabilities -notcontains $cap) {
            throw "sing-box build manifest is missing required capability '$cap'."
        }
    }
    if (($buildManifest.build.tags -notcontains 'with_v2ray_api') -or
        ($buildManifest.build.tags -notcontains 'with_theatropolis_managed_users')) {
        throw 'sing-box build manifest lacks required managed-user build tags.'
    }

    $sbExpectedSha = Get-ChecksumForAsset -ManifestText $sbManifestText -AssetName $sbArchiveName
    Write-Host "Downloading $sbArchiveName..."
    Download-File "$sbBase/$sbArchiveName" $sbArchivePath
    Assert-FileSha256 -Path $sbArchivePath -ExpectedHex $sbExpectedSha -Label $sbArchiveName

    # --- Extract & preflight staged binaries ---
    $theaExtractDir = Join-Path $tempRoot 'theatropolis-extracted'
    $sbExtractDir = Join-Path $tempRoot 'sing-box-extracted'
    Expand-Archive -LiteralPath $theaArchivePath -DestinationPath $theaExtractDir -Force
    Expand-Archive -LiteralPath $sbArchivePath -DestinationPath $sbExtractDir -Force

    $stagedAgent = Join-Path $theaExtractDir 'theatropolis-agent.exe'
    $stagedHelper = Join-Path $theaExtractDir 'theatropolis-update-helper.exe'
    $sbInnerDir = Join-Path $sbExtractDir "sing-box-$sbVer-windows-amd64"
    $stagedSingBox = Join-Path $sbInnerDir 'sing-box.exe'
    $stagedCronet = Join-Path $sbInnerDir 'libcronet.dll'
    $stagedLicense = Join-Path $sbInnerDir 'LICENSE'

    foreach ($file in @($stagedAgent, $stagedHelper, $stagedSingBox, $stagedCronet)) {
        if (-not (Test-Path -LiteralPath $file)) {
            throw "Verified archive is missing expected file: $file"
        }
    }

    $sbVerOutput = & $stagedSingBox version 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0 -or $sbVerOutput -notmatch 'with_v2ray_api' -or $sbVerOutput -notmatch 'with_theatropolis_managed_users') {
        throw "Staged sing-box.exe failed self-check: $sbVerOutput"
    }

    # --- Stop existing service, install binaries, secure state dir ---
    Stop-AgentServiceIfPresent

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    Copy-Item -LiteralPath $stagedAgent -Destination (Join-Path $InstallDir 'theatropolis-agent.exe') -Force
    Copy-Item -LiteralPath $stagedHelper -Destination (Join-Path $InstallDir 'theatropolis-update-helper.exe') -Force
    Copy-Item -LiteralPath $stagedSingBox -Destination (Join-Path $InstallDir 'sing-box.exe') -Force
    Copy-Item -LiteralPath $stagedCronet -Destination (Join-Path $InstallDir 'libcronet.dll') -Force
    if (Test-Path -LiteralPath $stagedLicense) {
        Copy-Item -LiteralPath $stagedLicense -Destination (Join-Path $InstallDir 'LICENSE.sing-box') -Force
    }

    Set-RestrictedDirectoryAcl -Path $StateDir

    $agentExe = Join-Path $InstallDir 'theatropolis-agent.exe'
    $singBoxExe = Join-Path $InstallDir 'sing-box.exe'

    # --- Enroll synchronously if a token was provided ---
    if ($Token.Trim()) {
        Write-Host "Enrolling Agent with Master $Master..."
        $tokenFile = Join-Path $StateDir 'enrollment-token'
        try {
            $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
            [IO.File]::WriteAllText($tokenFile, $Token.Trim(), $utf8NoBom)
            $enrollArgs = @(
                '--enroll-only',
                '--master', $Master,
                '--state-dir', $StateDir,
                '--sing-box', $singBoxExe,
                '--enrollment-token-file', $tokenFile
            )
            if ($CaFile.Trim()) {
                $enrollArgs += @('--ca-file', $CaFile.Trim())
            }
            & $agentExe @enrollArgs
            if ($LASTEXITCODE -ne 0) {
                throw "Agent enrollment failed with exit code $LASTEXITCODE."
            }
        } finally {
            if (Test-Path -LiteralPath $tokenFile) {
                Remove-Item -LiteralPath $tokenFile -Force -ErrorAction SilentlyContinue
            }
        }
    }

    # --- Configure Windows Firewall ---
    Write-Host 'Configuring Windows Firewall rules...'
    Ensure-FirewallRules -SingBoxExe $singBoxExe -AgentExe $agentExe

    # --- Install/update & start Windows Service ---
    $binPath = "`"$agentExe`" --master `"$Master`" --state-dir `"$StateDir`" --sing-box `"$singBoxExe`""
    if ($CaFile.Trim()) {
        $binPath += " --ca-file `"$($CaFile.Trim())`""
    }

    $existingSvc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($null -eq $existingSvc) {
        Write-Host "Creating Windows Service $ServiceName..."
        $scCreate = & sc.exe create $ServiceName binPath= $binPath start= auto DisplayName= "Theatropolis Agent" 2>&1
        if ($LASTEXITCODE -ne 0) {
            throw "Failed to create Windows Service ${ServiceName}: $scCreate"
        }
    } else {
        Write-Host "Updating Windows Service $ServiceName..."
        $scConfig = & sc.exe config $ServiceName binPath= $binPath start= auto DisplayName= "Theatropolis Agent" 2>&1
        if ($LASTEXITCODE -ne 0) {
            throw "Failed to update Windows Service ${ServiceName}: $scConfig"
        }
    }
    & sc.exe description $ServiceName "Theatropolis fleet proxy agent managing sing-box" | Out-Null
    & sc.exe failure $ServiceName reset= 86400 actions= restart/5000/restart/5000/restart/5000 | Out-Null
    & sc.exe failureflag $ServiceName 1 | Out-Null

    Write-Host "Starting $ServiceName service..."
    Start-Service -Name $ServiceName -ErrorAction Stop
    $svc = Get-Service -Name $ServiceName
    $svc.WaitForStatus('Running', [TimeSpan]::FromSeconds(20))

    Write-Host "Theatropolis Agent $theaTag (sing-box $sbTag) is installed and running as service '$ServiceName'."
} finally {
    if (Test-Path -LiteralPath $tempRoot) {
        Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
    }
}
