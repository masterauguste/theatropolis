<#
.SYNOPSIS
Uninstalls the Theatropolis Agent Windows Service, firewall rules, binaries, and state.
#>
[CmdletBinding()]
param(
    [string]$InstallDir = $(if ($env:ProgramFiles) { Join-Path $env:ProgramFiles 'Theatropolis' } else { 'C:\Program Files\Theatropolis' }),

    [string]$StateRoot = $(if ($env:ProgramData) { Join-Path $env:ProgramData 'Theatropolis' } else { 'C:\ProgramData\Theatropolis' }),

    [switch]$KeepState
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$ServiceName = 'TheatropolisAgent'

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Theatropolis Windows uninstaller must be run from an elevated Administrator PowerShell.'
}

$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($null -ne $svc) {
    if ($svc.Status -ne 'Stopped') {
        Write-Host "Stopping $ServiceName service..."
        Stop-Service -Name $ServiceName -Force -ErrorAction SilentlyContinue
        try {
            $svc.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
        } catch {
            Write-Warning "Timed out waiting for $ServiceName to stop."
        }
        Start-Sleep -Milliseconds 300
    }
    Write-Host "Removing $ServiceName service..."
    & sc.exe delete $ServiceName | Out-Null
}

if (Get-Command Get-NetFirewallRule -ErrorAction SilentlyContinue) {
    foreach ($name in @('Theatropolis sing-box (Inbound)', 'Theatropolis Agent Latency Probe')) {
        Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
    }
}

if (Test-Path -LiteralPath $InstallDir) {
    Write-Host "Removing $InstallDir..."
    Remove-Item -LiteralPath $InstallDir -Recurse -Force
}

if (-not $KeepState -and (Test-Path -LiteralPath $StateRoot)) {
    Write-Host "Removing $StateRoot..."
    Remove-Item -LiteralPath $StateRoot -Recurse -Force
}

Write-Host 'Theatropolis Agent has been uninstalled.'
