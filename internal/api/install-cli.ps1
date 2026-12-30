# aven CLI installer (Windows). Served by aven-server at GET /install.ps1.
#
#   & ([scriptblock]::Create((irm https://aven.example.com/install.ps1))) -Server https://aven.example.com
#
# Options:
#   -Server URL   aven-server to download from (https://, or http:// on this computer; or env AVEN_URL)
#   -Dir DIR      install directory (default: %LOCALAPPDATA%\Programs\Aven; or env AVEN_INSTALL_DIR)
#   -NoPath       do not add the directory to your user PATH
#
# The binary is checked against GET /downloads/aven-windows-<arch>.exe.sha256 before it is installed.
# No administrator rights are needed unless -Dir points to a directory you cannot write.
param(
    [string]$Server = $env:AVEN_URL,
    [string]$Dir = $env:AVEN_INSTALL_DIR,
    [switch]$NoPath
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # the progress bar slows downloads down in Windows PowerShell 5.1
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

function Get-CliArchitectures {
    # PROCESSOR_ARCHITEW6432 is the real architecture when a 32-bit PowerShell runs on 64-bit Windows.
    $machine = $env:PROCESSOR_ARCHITEW6432
    if (-not $machine) { $machine = $env:PROCESSOR_ARCHITECTURE }
    switch ($machine) {
        'AMD64' { return @('amd64') }
        'ARM64' { return @('arm64', 'amd64') } # Windows 11 on ARM also runs x64 programs
        default { throw "aven: unsupported architecture: $machine (x64 and ARM64 only)" }
    }
}

function Add-UserPath([string]$Directory) {
    # Read and write the raw value, so entries such as %USERPROFILE%\bin stay unexpanded.
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
        $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $entries = @($current -split ';' | Where-Object { $_ })
        $known = $entries | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') }
        if ($known -contains $Directory.TrimEnd('\')) { return $false }
        $key.SetValue('Path', (($entries + $Directory) -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
    } finally { $key.Dispose() }
    # Clearing an unused variable makes Windows tell running programs that the environment changed.
    [Environment]::SetEnvironmentVariable('AVEN_INSTALL_REFRESH', $null, 'User')
    return $true
}

if (-not $Server) { throw 'aven: -Server is required' }
$Server = $Server.TrimEnd('/')
if ($Server -notmatch '^(https://[A-Za-z0-9.:/_\[\]-]+|http://(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?)$') {
    throw 'aven: -Server must be an https:// URL (http:// only for this computer)'
}
if (-not $Dir) { $Dir = Join-Path $env:LOCALAPPDATA 'Programs\Aven' }
$Dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Dir)

$architectures = @(Get-CliArchitectures)
$available = @((Invoke-RestMethod -Uri "$Server/api/cli/downloads" -MaximumRedirection 0).files | ForEach-Object { $_.name })
$name = $architectures | ForEach-Object { "aven-windows-$_.exe" } | Where-Object { $available -contains $_ } | Select-Object -First 1
if (-not $name) { throw "aven: $Server has no Windows CLI for this computer ($($architectures[0]))" }

New-Item -ItemType Directory -Force -Path $Dir | Out-Null
$target = Join-Path $Dir 'aven.exe'
$download = Join-Path $Dir ('aven-' + [Guid]::NewGuid().ToString('N') + '.tmp')
$old = "$target.old"
try {
    Write-Host "aven: downloading $name from $Server"
    Invoke-WebRequest -Uri "$Server/downloads/$name" -OutFile $download -UseBasicParsing -MaximumRedirection 0
    $want = ([string](Invoke-RestMethod -Uri "$Server/downloads/$name.sha256" -MaximumRedirection 0)).Trim() -split '\s+' | Select-Object -First 1
    $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $download).Hash
    if ($want -notmatch '^[0-9a-fA-F]{64}$' -or $want -ne $got) { throw "aven: checksum mismatch (want $want, got $got)" }

    # A running aven.exe cannot be overwritten, but it can be renamed.
    Remove-Item -Force -LiteralPath $old -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $target) { Move-Item -Force -LiteralPath $target -Destination $old }
    try { Move-Item -LiteralPath $download -Destination $target } catch {
        if (Test-Path -LiteralPath $old) { Move-Item -Force -LiteralPath $old -Destination $target }
        throw
    }
    Remove-Item -Force -LiteralPath $old -ErrorAction SilentlyContinue
} finally {
    Remove-Item -Force -LiteralPath $download -ErrorAction SilentlyContinue
}
Write-Host "aven: installed $target"

if (-not $NoPath) {
    if (Add-UserPath $Dir) { Write-Host "aven: added $Dir to your user PATH" }
    if (($env:Path -split ';') -notcontains $Dir) { $env:Path = "$env:Path;$Dir" }
    Write-Host "aven: next: aven login $Server"
} else {
    Write-Host "aven: next: & '$target' login $Server"
}
