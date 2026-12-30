# Connects this Windows computer to an Aven server as a node, with Docker Desktop. Served at GET /install-agent.ps1.
#
#   & ([scriptblock]::Create((irm https://aven.example.com/install-agent.ps1))) -Server https://aven.example.com -Token TOKEN
#
# The agent runs as the container "aven-agent" in Docker Desktop's Linux engine and starts the apps next to it.
# No administrator rights are needed. Running the script again recreates the container and keeps the node's
# identity, which is in the volume "aven-agent". The token is only needed the first time.
param(
    [string]$Server = $env:AVEN_URL,
    [string]$Token = $env:AVEN_JOIN_TOKEN
)

$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

function Invoke-Docker([string[]]$Arguments) {
    # With 'Stop', Windows PowerShell 5.1 turns redirected stderr output of a program into a terminating error.
    # Callers check $LASTEXITCODE.
    $ErrorActionPreference = 'Continue'
    & $docker @Arguments 2>&1 | ForEach-Object { "$_" }
}

if ($Server -notmatch '^https://[A-Za-z0-9.:/_\[\]-]+$') { throw 'aven: -Server must be the https:// URL of the Aven server' }
$Server = $Server.TrimEnd('/')
if ($Token -notmatch '^[A-Za-z0-9_-]*$') { throw 'aven: the join token has unexpected characters' }

if ((Get-CimInstance Win32_OperatingSystem).ProductType -ne 1) {
    throw 'aven: Docker Desktop does not support Windows Server. In Add node, choose Windows Server (Hyper-V VM).'
}
if (Get-Service -Name AvenServer -ErrorAction SilentlyContinue) {
    throw 'aven: this computer already runs the Aven server, which deploys to it as its local node.'
}
$docker = (Get-Command docker.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
if (-not $docker) {
    $docker = Join-Path $env:ProgramFiles 'Docker\Docker\resources\bin\docker.exe'
    if (-not (Test-Path -LiteralPath $docker)) {
        throw 'aven: Docker Desktop is not installed. Install it with "winget install Docker.DockerDesktop", start it, then run this command again.'
    }
}
$engine = Invoke-Docker @('info', '--format', '{{.OSType}}') | Select-Object -Last 1
if ($LASTEXITCODE -ne 0) { throw 'aven: Docker Desktop is not running. Start it, wait until it is ready, then run this command again.' }
if ($engine -ne 'linux') { throw 'aven: Docker Desktop uses Windows containers. Choose "Switch to Linux containers" in its tray menu, then run this command again.' }

$script = [string](Invoke-RestMethod -Uri "$Server/agent-container.sh" -MaximumRedirection 0)
if (-not $script.StartsWith('#!/bin/sh')) { throw "aven: $Server did not return the agent script. Is it an Aven server of the current version?" }

Write-Host 'aven: downloading the agent image'
$image = 'docker:29-cli'
$output = Invoke-Docker @('pull', '--quiet', $image)
if ($LASTEXITCODE -ne 0) { throw "aven: could not download $image. $output" }

# The agent and the proxy share this volume for unix sockets. The agent opens them at the path Docker reports.
$output = Invoke-Docker @('volume', 'create', '--label', 'aven.managed=true', 'aven-proxy-wake')
if ($LASTEXITCODE -ne 0) { throw "aven: could not create a volume. $output" }
$sockets = Invoke-Docker @('volume', 'inspect', '--format', '{{.Mountpoint}}', 'aven-proxy-wake') | Select-Object -Last 1
if ($LASTEXITCODE -ne 0) { throw "aven: could not read a volume. $sockets" }

Invoke-Docker @('rm', '-f', 'aven-agent') | Out-Null
# The token and the script go through the environment of this process, not the command line.
$env:AVEN_JOIN_TOKEN = $Token
$env:AVEN_SERVER_URL = $Server
$env:AVEN_AGENT_BOOT = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($script))
try {
    # Host network and PID namespace, and privileges: network logs and port detection look into the app containers.
    $output = Invoke-Docker @('run', '-d', '--name', 'aven-agent', '--restart', 'always', '--privileged',
        '--network', 'host', '--pid', 'host', '--log-driver', 'local',
        '-v', '/var/run/docker.sock:/var/run/docker.sock', '-v', 'aven-agent:/var/lib/aven-agent', '-v', "aven-proxy-wake:$sockets",
        '-e', 'AVEN_SERVER_URL', '-e', 'AVEN_JOIN_TOKEN', '-e', 'AVEN_AGENT_BOOT', '--entrypoint', 'sh', $image,
        '-c', 'echo $AVEN_AGENT_BOOT | base64 -d > /tmp/agent.sh && exec sh /tmp/agent.sh')
    if ($LASTEXITCODE -ne 0) { throw "aven: could not start the agent container. $output" }
} finally {
    Remove-Item Env:AVEN_JOIN_TOKEN, Env:AVEN_SERVER_URL, Env:AVEN_AGENT_BOOT -ErrorAction SilentlyContinue
}

Write-Host 'aven: waiting for the agent to join'
$deadline = (Get-Date).AddMinutes(3)
$joined = $false
do {
    Start-Sleep -Seconds 2
    Invoke-Docker @('exec', 'aven-agent', 'test', '-s', '/var/lib/aven-agent/credentials.json') | Out-Null
    $joined = $LASTEXITCODE -eq 0
} while (-not $joined -and (Get-Date) -lt $deadline)
# An error right after joining, such as port 80 or 443 being in use, shows up as restarts.
if ($joined) { Start-Sleep -Seconds 15 }
$restarts = Invoke-Docker @('inspect', '--format', '{{.RestartCount}}', 'aven-agent') | Select-Object -Last 1
if (-not $joined -or $restarts -ne '0') {
    Invoke-Docker @('logs', '--tail', '15', 'aven-agent') | Write-Host
    if (-not $joined) {
        Invoke-Docker @('rm', '-f', 'aven-agent') | Out-Null
        throw 'aven: the agent did not join. The token may be invalid or expired. Create a new command in Add node.'
    }
    throw 'aven: the agent joined but does not run steadily. See the messages above, for example for a port that is already in use.'
}
Write-Host 'aven: this computer is connected as a node.'
Write-Host 'aven: turn on "Start Docker Desktop when you sign in" in its settings, and turn off automatic sleep in Windows.'
