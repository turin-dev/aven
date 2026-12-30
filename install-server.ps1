[CmdletBinding()]
param(
    [string]$Version = 'latest',
    [string]$PublicUrl = '',
    [string]$BaseDomain = '',
    [string]$AdminPassword = '',
    [switch]$NoStart,
    [switch]$Uninstall,
    [switch]$Yes
)

$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

function Assert-Administrator {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]::new($identity)
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'Run this installer from an elevated PowerShell window.'
    }
}

function Download-Asset($Asset, $Destination) {
    if (-not $Asset) { throw "Release asset was not found: $Destination" }
    Invoke-WebRequest -Uri $Asset.browser_download_url -OutFile $Destination -UseBasicParsing
}

function Get-ExpectedHash([string]$Name, [string]$Checksums) {
    foreach ($line in ($Checksums -split "`n")) {
        $parts = $line.Trim() -split '\s+', 2
        if ($parts.Length -eq 2 -and [IO.Path]::GetFileName($parts[1].TrimStart('*')) -eq $Name) {
            return $parts[0].ToLowerInvariant()
        }
    }
    throw "No SHA-256 entry found for $Name."
}

function Assert-Checksum([string]$Path, [string]$Name, [string]$Checksums) {
    $expected = Get-ExpectedHash $Name $Checksums
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { throw "SHA-256 check failed for $Name." }
}

function Get-AvenSetting([string]$EnvFile, [string]$Name, [string]$Default) {
    # The Windows service inherits machine settings, then loads unset keys from aven.env.
    $value = [Environment]::GetEnvironmentVariable($Name, 'Machine')
    if (-not $value -and [IO.File]::Exists($EnvFile)) {
        foreach ($line in [IO.File]::ReadLines($EnvFile)) {
            if ($line -match ('^\s*(?:export\s+)?' + [regex]::Escape($Name) + '\s*=(.*)$')) { $value = $Matches[1].Trim() }
        }
    }
    if (-not $value) { $value = $Default }
    return $value
}

function Get-DataDir([string]$EnvFile, [string]$DefaultDataDir) {
    return Get-AvenSetting $EnvFile 'AVEN_DATA' $DefaultDataDir
}

function Invoke-Quiet([string]$Path, [string[]]$Arguments) {
    # With 'Stop', Windows PowerShell 5.1 turns redirected stderr output of a program into a terminating error.
    # Callers check $LASTEXITCODE.
    $ErrorActionPreference = 'Continue'
    & $Path @Arguments 2>$null
}

function Get-FirewallRules {
    return @(
        @{ Name = 'Aven HTTP'; Protocol = 'TCP'; Port = '80'; Remote = 'Any' },
        @{ Name = 'Aven HTTPS'; Protocol = 'TCP'; Port = '443'; Remote = 'Any' },
        @{ Name = 'Aven HTTPS QUIC'; Protocol = 'UDP'; Port = '443'; Remote = 'Any' },
        @{ Name = 'Aven public route from local proxy'; Protocol = 'TCP'; Port = '7071'; Remote = 'LocalSubnet' },
        @{ Name = 'Aven traces from local containers'; Protocol = 'TCP'; Port = '4318'; Remote = 'LocalSubnet' },
        @{ Name = 'Aven wake from local proxy'; Protocol = 'TCP'; Port = '5381'; Remote = 'LocalSubnet' }
    )
}

function Get-InstalledFirewallRules {
    # Older installers opened the plain-HTTP dashboard port (7070) to the local subnet. The dashboard now
    # listens on loopback only, so that rule is included to be dropped.
    foreach ($name in (@('Aven API from local containers') + @(Get-FirewallRules | ForEach-Object { $_.Name }))) {
        Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue
    }
}

function Set-FirewallRules {
    # The old rules go only after every new one exists, so a failure leaves the previous version reachable.
    $previous = @(Get-InstalledFirewallRules)
    $added = @()
    try {
        foreach ($rule in (Get-FirewallRules)) {
            $added += New-NetFirewallRule -DisplayName $rule.Name -Direction Inbound -Action Allow -Protocol $rule.Protocol -LocalPort $rule.Port -RemoteAddress $rule.Remote -Profile Any
        }
    } catch {
        $added | Remove-NetFirewallRule -ErrorAction SilentlyContinue
        throw
    }
    $previous | Remove-NetFirewallRule
}

function Test-GitOnPath([string]$SearchPath) {
    # The service runs as SYSTEM, so a Git installation on a user's PATH does not count.
    foreach ($directory in ($SearchPath -split [IO.Path]::PathSeparator)) {
        if ($directory -and [IO.File]::Exists([IO.Path]::Combine([Environment]::ExpandEnvironmentVariables($directory.Trim('"')), 'git.exe'))) { return $true }
    }
    return $false
}

function Stop-AvenService {
    $service = Get-Service -Name AvenServer -ErrorAction SilentlyContinue
    if (-not $service) { return }
    if ($service.Status -ne 'Stopped') { Stop-Service -Name AvenServer -Force }
    $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(60))
}

function Backup-Database([string]$Dir) {
    $db = [IO.Path]::Combine($Dir, 'aven.db')
    if (-not [IO.File]::Exists($db)) { return }
    # The database and its sidecar files belong together only while no server uses them. Without the service,
    # aven-server may still run in a console window.
    try { [IO.File]::Open($db, 'Open', 'ReadWrite', 'None').Dispose() } catch {
        throw "$db is in use or cannot be opened. Stop every aven-server process, then rerun this installer. ($($_.Exception.Message))"
    }
    $backupDir = [IO.Path]::Combine($Dir, 'backups')
    New-Item -ItemType Directory -Force -Path $backupDir | Out-Null
    $backup = [IO.Path]::Combine($backupDir, "aven-pre-upgrade-$(Get-Date -Format 'yyyyMMdd-HHmmss').db")
    Copy-Item -LiteralPath $db -Destination $backup
    foreach ($suffix in @('-wal', '-shm')) {
        if ([IO.File]::Exists("$db$suffix")) { Copy-Item -LiteralPath "$db$suffix" -Destination "$backup$suffix" }
    }
    return $backup
}

function Copy-ExistingFiles([string[]]$Names, [string]$From, [string]$To) {
    New-Item -ItemType Directory -Force -Path $To | Out-Null
    foreach ($name in $Names) {
        $source = [IO.Path]::Combine($From, $name)
        if ([IO.File]::Exists($source)) { Copy-Item -Force -LiteralPath $source -Destination ([IO.Path]::Combine($To, $name)) }
    }
}

function Get-LocalEndpoint([string]$Listen) {
    # AVEN_LISTEN may be ':7070', a wildcard address or a specific address.
    $at = $Listen.LastIndexOf(':')
    if ($at -lt 0) { return $null }
    $address = $Listen.Substring(0, $at).Trim('[', ']')
    $port = 0
    if (-not [int]::TryParse($Listen.Substring($at + 1), [ref]$port)) { return $null }
    if ($address -in @('', '0.0.0.0')) { $address = '127.0.0.1' }
    if ($address -eq '::') { $address = '::1' }
    return @{ Address = $address; Port = $port }
}

function Get-PemCertificate([string]$Path) {
    # Returns the first certificate of a PEM file, which is the one the server presents.
    if ([IO.File]::ReadAllText($Path) -notmatch '(?s)-----BEGIN CERTIFICATE-----(.+?)-----END CERTIFICATE-----') { throw "$Path has no certificate." }
    return , [Convert]::FromBase64String(($Matches[1] -replace '\s', ''))
}

function Get-TlsStatus([string]$Address, [int]$Port, [string]$HostName, [byte[]]$Certificate) {
    # Sends one HTTPS request to the local server and returns the HTTP status. The certificate must be exactly the
    # configured one. Whether this computer trusts its issuer does not matter. This is C# because .NET may call
    # the certificate callback on a thread that cannot run PowerShell.
    if (-not ('AvenInstaller.TlsProbe' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Net.Security;
using System.Net.Sockets;
using System.Security.Authentication;
using System.Text;
namespace AvenInstaller {
    public static class TlsProbe {
        public static int Status(string address, int port, string host, byte[] certificate) {
            string want = Convert.ToBase64String(certificate);
            using (var client = new TcpClient(address, port)) {
                client.ReceiveTimeout = client.SendTimeout = 5000;
                using (var tls = new SslStream(client.GetStream(), false, (s, c, chain, e) => c != null && Convert.ToBase64String(c.GetRawCertData()) == want)) {
                    tls.AuthenticateAsClient(host, null, SslProtocols.Tls12, false);
                    byte[] request = Encoding.ASCII.GetBytes("GET /api/cli/downloads HTTP/1.1\r\nHost: " + host + "\r\nConnection: close\r\n\r\n");
                    tls.Write(request, 0, request.Length);
                    string line = new StreamReader(tls, Encoding.ASCII).ReadLine() ?? "";
                    string[] parts = line.Split(' ');
                    int status;
                    return parts.Length > 1 && int.TryParse(parts[1], out status) ? status : 0;
                }
            }
        }
    }
}
'@
    }
    return [AvenInstaller.TlsProbe]::Status($Address, $Port, $HostName, $Certificate)
}

function Test-AvenResponds($Endpoint, [string]$CertificateFile, [string]$PublicUrl) {
    if ($CertificateFile) {
        try {
            $hostName = 'localhost'
            $uri = $null
            if ($PublicUrl -and [Uri]::TryCreate($PublicUrl, [UriKind]::Absolute, [ref]$uri)) { $hostName = $uri.DnsSafeHost }
            return (Get-TlsStatus $Endpoint.Address $Endpoint.Port $hostName (Get-PemCertificate $CertificateFile)) -eq 200
        } catch { return $false }
    }
    $target = $Endpoint.Address
    if ($target.Contains(':')) { $target = "[$target]" }
    try {
        $response = Invoke-WebRequest -Uri "http://$($target):$($Endpoint.Port)/api/cli/downloads" -UseBasicParsing -TimeoutSec 5
        return $response.StatusCode -eq 200
    } catch { return $false }
}

function Wait-AvenReady([string]$EnvFile, [int]$TimeoutSeconds) {
    $endpoint = Get-LocalEndpoint (Get-AvenSetting $EnvFile 'AVEN_LISTEN' '127.0.0.1:7070')
    if (-not $endpoint) { return (Get-Service -Name AvenServer).Status -eq 'Running' }
    $certificate = Get-AvenSetting $EnvFile 'AVEN_TLS_CERT' ''
    $publicAddress = Get-AvenSetting $EnvFile 'AVEN_PUBLIC_URL' ''
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    do {
        # The recovery actions restart a failed service, so a stopped service is not final yet.
        if ((Get-Service -Name AvenServer).Status -eq 'Running' -and (Test-AvenResponds $endpoint $certificate $publicAddress)) { return $true }
        Start-Sleep -Seconds 2
    } while ((Get-Date) -lt $deadline)
    return $false
}

function Uninstall-Aven([string]$ProgramRoot, [string]$DataRoot, [string]$EnvFile, [string[]]$Files, [bool]$Confirmed) {
    $service = Get-Service -Name AvenServer -ErrorAction SilentlyContinue
    if (-not $service -and -not (Test-Path -LiteralPath $ProgramRoot)) { throw 'Aven is not installed on this computer.' }
    $dir = Get-DataDir $EnvFile (Join-Path $DataRoot 'data')
    Write-Host "Removes: the AvenServer service, $ProgramRoot, the Aven firewall rules and the aven-proxy container"
    Write-Host "Keeps:   $DataRoot and $dir (settings, database, master.key), app containers, volumes, Docker Desktop"
    if (-not $Confirmed -and (Read-Host 'Type yes to uninstall Aven') -ne 'yes') {
        Write-Host 'Nothing was changed.'
        return
    }

    if ($service) {
        Stop-AvenService
        sc.exe delete AvenServer | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not delete the AvenServer service.' }
    }
    $docker = Get-AvenSetting $EnvFile 'AVEN_DOCKER_BIN' (Join-Path $env:ProgramFiles 'Docker\Docker\resources\bin\docker.exe')
    $proxyRemoved = $false
    if (Test-Path -LiteralPath $docker) {
        $env:DOCKER_HOST = Get-AvenSetting $EnvFile 'DOCKER_HOST' 'npipe:////./pipe/docker_engine'
        Invoke-Quiet $docker @('rm', '-f', 'aven-proxy') | Out-Null
        $proxyRemoved = $LASTEXITCODE -eq 0
    }
    if (-not $proxyRemoved) {
        Write-Warning 'The aven-proxy container was not removed. Start Docker Desktop and run: docker rm -f aven-proxy'
    }
    @(Get-InstalledFirewallRules) | Remove-NetFirewallRule
    foreach ($name in $Files) {
        $path = Join-Path $ProgramRoot $name
        if (Test-Path -LiteralPath $path) { Remove-Item -Force -LiteralPath $path }
    }
    if ((Test-Path -LiteralPath $ProgramRoot) -and -not (Get-ChildItem -Force -LiteralPath $ProgramRoot | Select-Object -First 1)) {
        Remove-Item -Force -LiteralPath $ProgramRoot
    }
    Write-Host "Aven was uninstalled. Settings and data are still in $DataRoot"
    Write-Host 'App containers keep running. List them with: docker ps -a --filter label=aven.managed=true'
}

function Assert-DatabaseIsMigrated([string]$EnvFile, [string]$DefaultDataDir) {
    $dir = Get-DataDir $EnvFile $DefaultDataDir
    $oldDb = [IO.Path]::Combine($dir, 'keel.db')
    if ([IO.File]::Exists($oldDb) -and -not [IO.File]::Exists([IO.Path]::Combine($dir, 'aven.db'))) {
        throw "Found $oldDb. Stop AvenServer, back up the database, its sidecar files and master.key, and migrate to aven.db before installing."
    }
}

function Test-EncryptsVariables([string]$ServerExe, [string]$Dir) {
    # aven-server writes this text into the database when it encrypts the variables (internal/store/varcrypt.go).
    $mark = 'variables are encrypted: this aven-server is too old'
    $db = [IO.Path]::Combine($Dir, 'aven.db')
    if (-not [IO.File]::Exists($db)) { return $false }
    if (-not (Select-String -LiteralPath $ServerExe -SimpleMatch -Pattern $mark -Quiet)) { return $false }
    foreach ($file in @($db, "$db-wal")) {
        if ([IO.File]::Exists($file) -and (Select-String -LiteralPath $file -SimpleMatch -Pattern $mark -Quiet)) { return $false }
    }
    return $true
}

function Ensure-DockerDesktop {
    $dockerRoot = Join-Path $env:ProgramFiles 'Docker\Docker'
    $dockerPath = Join-Path $dockerRoot 'resources\bin\docker.exe'
    $desktopPath = Join-Path $dockerRoot 'Docker Desktop.exe'
    $perUserDesktopPath = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\Docker Desktop.exe'
    $perUserDockerPath = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\resources\bin\docker.exe'

    if (-not (Test-Path -LiteralPath $dockerPath)) {
        if ((Test-Path -LiteralPath $perUserDesktopPath) -or (Test-Path -LiteralPath $perUserDockerPath)) {
            throw 'A per-user Docker Desktop installation was found. Uninstall it, then rerun this installer from an elevated PowerShell window so Docker Desktop can be installed for all users.'
        }

        $installerPath = Join-Path ([IO.Path]::GetTempPath()) ("Docker-Desktop-Installer-" + [Guid]::NewGuid().ToString('N') + '.exe')
        try {
            Write-Host 'Docker Desktop was not found. Downloading the official installer...'
            Invoke-WebRequest -Uri 'https://desktop.docker.com/win/main/amd64/Docker%20Desktop%20Installer.exe' -OutFile $installerPath -UseBasicParsing
            $signature = Get-AuthenticodeSignature -FilePath $installerPath
            if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Subject -notmatch '(?i)Docker') {
                throw 'The Docker Desktop installer signature could not be verified as a valid Docker signature.'
            }

            Write-Host 'Installing Docker Desktop for all users. The installer will not accept the license agreement on your behalf.'
            $installProcess = Start-Process -FilePath $installerPath -ArgumentList @('install', '--quiet') -Wait -PassThru
            if ($installProcess.ExitCode -in @(3010, 1641)) {
                throw 'Docker Desktop setup requires a Windows restart. Restart Windows, then run the Aven installer again.'
            }
            if ($installProcess.ExitCode -ne 0) {
                throw "Docker Desktop setup failed with exit code $($installProcess.ExitCode)."
            }
        } finally {
            Remove-Item -Force -LiteralPath $installerPath -ErrorAction SilentlyContinue
        }
    }

    if (-not (Test-Path -LiteralPath $dockerPath)) {
        throw 'Docker Desktop installation completed, but docker.exe was not found in C:\Program Files\Docker\Docker. Check the Docker Desktop installation and rerun this installer.'
    }
    if (-not (Test-Path -LiteralPath $desktopPath)) {
        throw 'Docker Desktop is installed, but Docker Desktop.exe was not found. Repair Docker Desktop, then rerun this installer.'
    }

    $env:DOCKER_HOST = 'npipe:////./pipe/docker_engine'
    Remove-Item Env:DOCKER_CONTEXT -ErrorAction SilentlyContinue

    if (-not (Get-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue)) {
        Write-Host 'Starting Docker Desktop...'
        Start-Process -FilePath $desktopPath
    }
    Write-Host 'Waiting for Docker Desktop Linux engine. Accept its license agreement in the Docker Desktop window if prompted.'

    $deadline = (Get-Date).AddMinutes(10)
    $switchAttempted = $false
    $dockerType = ''
    do {
        $dockerOutput = Invoke-Quiet $dockerPath @('info', '--format', '{{.OSType}}')
        $dockerExitCode = $LASTEXITCODE
        $dockerType = ($dockerOutput | Select-Object -First 1)
        if ($dockerType) { $dockerType = $dockerType.Trim() }

        if ($dockerExitCode -eq 0 -and $dockerType -eq 'linux') {
            return $dockerPath
        }
        if ($dockerExitCode -eq 0 -and $dockerType -eq 'windows' -and -not $switchAttempted) {
            $switchAttempted = $true
            Write-Host 'Switching Docker Desktop to its Linux engine...'
            Invoke-Quiet $dockerPath @('desktop', 'engine', 'use', 'linux') | Out-Null
            if ($LASTEXITCODE -ne 0) {
                Write-Host 'Switch Docker Desktop to Linux containers from its tray menu. The installer will keep waiting.'
            }
        }
        Start-Sleep -Seconds 5
    } while ((Get-Date) -lt $deadline)

    throw "Docker Desktop did not become ready in Linux-container mode within 10 minutes. Accept any license agreement, confirm the Linux engine is running, then rerun this installer. Last reported engine type: '$dockerType'."
}

Assert-Administrator

$dataRoot = Join-Path $env:ProgramData 'Aven'
$dataDir = Join-Path $dataRoot 'data'
$envFile = Join-Path $dataRoot 'aven.env'
$programRoot = Join-Path $env:ProgramFiles 'Aven'
$programFiles = @(
    'aven-server-windows-amd64.exe',
    'aven-windows-amd64.exe',
    'aven-agent-linux-amd64',
    'aven-agent-linux-arm64',
    'railpack.exe'
)

if ($Uninstall) {
    Uninstall-Aven $programRoot $dataRoot $envFile ($programFiles + 'aven-server-windows-amd64.exe.prev') ([bool]$Yes)
    return
}

$os = Get-CimInstance Win32_OperatingSystem
if ($os.ProductType -ne 1) {
    throw 'This script installs the Aven manager on Windows 10/11. For a Windows Server region, download install-region-vm.ps1 from the Aven release and run it; it creates an Ubuntu VM. After its Linux agent joins, pair the Hyper-V host from Admin > Server nodes to control VM power in Aven.'
}
if (-not [Environment]::Is64BitOperatingSystem -or [int]$os.BuildNumber -lt 19045 -or ([int]$os.BuildNumber -gt 19045 -and [int]$os.BuildNumber -lt 22631)) {
    throw 'Use 64-bit Windows 10 22H2 (build 19045) or Windows 11 23H2 (build 22631) or later.'
}
if ((Get-CimInstance Win32_Processor | Select-Object -First 1).Architecture -ne 9) {
    throw 'This Aven release requires an x64 Windows processor.'
}
if ($PublicUrl) {
    if ($PublicUrl.Contains("`n") -or $PublicUrl.Contains("`r")) { throw 'PublicUrl must be a single-line URL.' }
    $publicUri = $null
    if (-not [Uri]::TryCreate($PublicUrl, [UriKind]::Absolute, [ref]$publicUri) -or $publicUri.Scheme -notin @('http', 'https')) {
        throw 'PublicUrl must be an absolute http:// or https:// URL.'
    }
}
if ($BaseDomain -and $BaseDomain -notmatch '^[A-Za-z0-9.-]+$') { throw 'BaseDomain must contain only letters, digits, dots, and hyphens.' }

Assert-DatabaseIsMigrated $envFile $dataDir
$dockerPath = Ensure-DockerDesktop

if ($Version -eq 'latest') {
    $release = Invoke-RestMethod -Uri 'https://api.github.com/repos/turin-dev/aven/releases/latest' -Headers @{ 'User-Agent' = 'Aven-Windows-Installer' }
} else {
    $tag = if ($Version.StartsWith('v')) { $Version } else { "v$Version" }
    $release = Invoke-RestMethod -Uri "https://api.github.com/repos/turin-dev/aven/releases/tags/$tag" -Headers @{ 'User-Agent' = 'Aven-Windows-Installer' }
}
$versionTag = $release.tag_name
$assetNames = @(
    'checksums.txt',
    'aven-server-windows-amd64.exe',
    'aven-windows-amd64.exe',
    'aven-agent-linux-amd64',
    'aven-agent-linux-arm64'
)
$assets = @{}
foreach ($name in $assetNames) {
    $assets[$name] = $release.assets | Where-Object { $_.name -eq $name } | Select-Object -First 1
    if (-not $assets[$name]) { throw "Release $versionTag does not contain $name." }
}

$downloadRoot = Join-Path ([IO.Path]::GetTempPath()) ("aven-install-" + [Guid]::NewGuid().ToString('N'))
$previousFiles = Join-Path $downloadRoot 'previous'
New-Item -ItemType Directory -Force -Path $downloadRoot, $programRoot, $dataDir | Out-Null
$generatedAdminPassword = $false
$service = $null
$wasRunning = $false
$filesReplaced = $false
$newVersionStarted = $false

try {
    foreach ($name in $assetNames) {
        if ($name -eq 'checksums.txt') { continue }
        Download-Asset $assets[$name] (Join-Path $downloadRoot $name)
    }
    Download-Asset $assets['checksums.txt'] (Join-Path $downloadRoot 'checksums.txt')
    $checksums = Get-Content -Raw -LiteralPath (Join-Path $downloadRoot 'checksums.txt')
    foreach ($name in ($assetNames | Where-Object { $_ -ne 'checksums.txt' })) {
        Assert-Checksum (Join-Path $downloadRoot $name) $name $checksums
    }

    $railpackRelease = Invoke-RestMethod -Uri 'https://api.github.com/repos/railwayapp/railpack/releases/latest' -Headers @{ 'User-Agent' = 'Aven-Windows-Installer' }
    $railpackName = "railpack-$($railpackRelease.tag_name)-x86_64-pc-windows-msvc.zip"
    $railpackAsset = $railpackRelease.assets | Where-Object { $_.name -eq $railpackName } | Select-Object -First 1
    if (-not $railpackAsset) { throw "Railpack Windows release asset was not found: $railpackName" }
    $railpackZip = Join-Path $downloadRoot $railpackName
    Download-Asset $railpackAsset $railpackZip
    if ($railpackAsset.digest -match '^sha256:([0-9a-fA-F]{64})$') {
        Assert-Checksum $railpackZip $railpackName "$($Matches[1])  $railpackName"
    } else {
        throw "GitHub did not report a SHA-256 digest for $railpackName."
    }
    $railpackDir = Join-Path $downloadRoot 'railpack'
    Expand-Archive -Force -LiteralPath $railpackZip -DestinationPath $railpackDir
    $railpackExe = Get-ChildItem -LiteralPath $railpackDir -Filter railpack.exe -Recurse | Select-Object -First 1
    if (-not $railpackExe) { throw 'The Railpack archive did not contain railpack.exe.' }

    $currentDataDir = Get-DataDir $envFile $dataDir
    if (Test-EncryptsVariables (Join-Path $downloadRoot 'aven-server-windows-amd64.exe') $currentDataDir) {
        $keyFile = [IO.Path]::Combine($currentDataDir, 'master.key')
        Write-Warning "This version encrypts all stored variables with $keyFile. If you lose that key, they cannot be recovered."
        Write-Warning 'Keep a copy of the key outside this computer. Database backups do not include it.'
        Write-Warning 'Older versions cannot open the encrypted database. Going back needs the copy from before the upgrade and loses every later change.'
        Write-Host 'The upgrade continues in 30 seconds. Press Ctrl+C to stop and copy the key first.'
        Start-Sleep -Seconds 30
    }

    $service = Get-Service -Name AvenServer -ErrorAction SilentlyContinue
    if ($service) {
        $wasRunning = $service.Status -ne 'Stopped'
        Stop-AvenService
    }
    # -Uninstall keeps the database, so there can be one without a service.
    $backup = Backup-Database $currentDataDir
    if ($backup) { Write-Host "Database backup: $backup" }

    Copy-ExistingFiles $programFiles $programRoot $previousFiles
    $filesReplaced = $true
    foreach ($name in ($assetNames | Where-Object { $_ -ne 'checksums.txt' })) {
        Copy-Item -Force -LiteralPath (Join-Path $downloadRoot $name) -Destination (Join-Path $programRoot $name)
    }
    Copy-Item -Force -LiteralPath $railpackExe.FullName -Destination (Join-Path $programRoot 'railpack.exe')
    $previousServer = Join-Path $previousFiles 'aven-server-windows-amd64.exe'
    if (Test-Path -LiteralPath $previousServer) {
        Copy-Item -Force -LiteralPath $previousServer -Destination (Join-Path $programRoot 'aven-server-windows-amd64.exe.prev')
    }

    icacls.exe $dataRoot /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not restrict access to the Aven data directory.' }

    if (-not (Test-Path -LiteralPath $envFile)) {
        if (-not $AdminPassword) {
            $bytes = New-Object byte[] 32
            $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
            try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
            $AdminPassword = -join ($bytes | ForEach-Object { $_.ToString('x2') })
            $generatedAdminPassword = $true
        }
        if ($AdminPassword.Length -lt 8 -or $AdminPassword.Contains("`n") -or $AdminPassword.Contains("`r")) {
            throw 'AdminPassword must be at least 8 characters and contain no newline.'
        }
        $settings = @(
            "AVEN_DATA=$dataDir",
            "AVEN_DOCKER_BIN=$dockerPath",
            "AVEN_RAILPACK_BIN=$(Join-Path $programRoot 'railpack.exe')",
            "AVEN_AGENT_BIN_DIR=$programRoot",
            'DOCKER_HOST=npipe:////./pipe/docker_engine',
            'AVEN_LISTEN=127.0.0.1:7070',
            'AVEN_SELF_PROJECT=off',
            "AVEN_ADMIN_PASSWORD=$AdminPassword"
        )
        if ($PublicUrl) { $settings += "AVEN_PUBLIC_URL=$PublicUrl" }
        if ($BaseDomain) { $settings += "AVEN_BASE_DOMAIN=$BaseDomain" }
        $utf8 = [Text.UTF8Encoding]::new($false)
        [IO.File]::WriteAllLines($envFile, $settings, $utf8)
    }

    icacls.exe $envFile /inheritance:r /grant:r '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not restrict access to the Aven settings file.' }

    $serverExe = Join-Path $programRoot 'aven-server-windows-amd64.exe'
    $binaryPath = '"{0}"' -f $serverExe
    if (-not (Get-Service -Name AvenServer -ErrorAction SilentlyContinue)) {
        New-Service -Name AvenServer -BinaryPathName $binaryPath -DisplayName 'Aven Server' -StartupType Automatic | Out-Null
    }
    # Set the path through CIM. Windows PowerShell 5.1 drops the inner quotes when it passes the path to sc.exe.
    $change = Get-CimInstance Win32_Service -Filter "Name='AvenServer'" | Invoke-CimMethod -MethodName Change -Arguments @{ PathName = $binaryPath }
    if ($change.ReturnValue -ne 0) { throw "Could not configure the Aven service executable path (error $($change.ReturnValue))." }
    sc.exe config AvenServer start= delayed-auto | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not configure the Aven service start type.' }
    sc.exe failure AvenServer reset= 86400 actions= restart/5000/restart/15000/restart/30000 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not configure Aven service recovery actions.' }
    sc.exe failureflag AvenServer 1 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not enable Aven service recovery actions.' }

    Set-FirewallRules

    if ($generatedAdminPassword) { Write-Host "Initial admin password (save it now): $AdminPassword" }
    Write-Host "Settings: $envFile"
    Write-Host "Data: $currentDataDir"
    Write-Host 'Logs: Get-Content "$env:ProgramData\Aven\logs\aven-server.log" -Wait'
    if ($NoStart) {
        Write-Host "Aven $versionTag installed. Start it with: Start-Service AvenServer"
    } else {
        # From here on the new version may have changed the database, so the old files are not put back.
        $newVersionStarted = $true
        Start-Service -Name AvenServer
        Write-Host 'Waiting for Aven to answer. The first start also downloads the proxy image.'
        if (-not (Wait-AvenReady $envFile 180)) {
            $logFile = Join-Path $dataRoot 'logs\aven-server.log'
            if (Test-Path -LiteralPath $logFile) { Get-Content -LiteralPath $logFile -Tail 30 | Write-Host }
            throw "Aven $versionTag is installed but did not answer within 3 minutes. Check that Docker Desktop is running, and see $logFile"
        }
        Write-Host "Aven $versionTag is running."
    }
    $machinePath = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    if (-not (Test-GitOnPath $machinePath)) {
        Write-Warning 'Git was not found on the machine PATH. Aven needs it to deploy from Git repositories.'
        Write-Warning 'Install Git for Windows for all users (winget install --id Git.Git --scope machine), then restart Windows.'
    }
} catch {
    if ($service -and -not $newVersionStarted) {
        Write-Warning 'The installation failed before the new version started. Putting the previous files back.'
        try {
            if ($filesReplaced) { Copy-ExistingFiles $programFiles $previousFiles $programRoot }
            if ($wasRunning) {
                Start-Service -Name AvenServer
                Write-Warning 'The previous version was started again.'
            }
        } catch { Write-Warning "Could not restore the previous version: $_" }
    }
    throw
} finally {
    Remove-Item -Recurse -Force -LiteralPath $downloadRoot -ErrorAction SilentlyContinue
}
