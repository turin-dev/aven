# Tests the PowerShell scripts without changing the computer. Service, firewall, CIM and download commands
# are replaced by fakes, and all files go to a temporary directory.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/test-windows-scripts.ps1
#
# Also runs with PowerShell 7 on Linux.
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$temp = Join-Path ([IO.Path]::GetTempPath()) ('aven-script-test-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temp | Out-Null
$script:failed = 0
$savedEnv = @{}
foreach ($name in @('ProgramData', 'ProgramFiles', 'LOCALAPPDATA', 'DOCKER_HOST', 'PROCESSOR_ARCHITECTURE', 'PROCESSOR_ARCHITEW6432')) {
    $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name)
}

function Test([string]$Name, [scriptblock]$Body) {
    try { & $Body; Write-Host "ok   $Name" } catch {
        $script:failed++
        Write-Host "FAIL $Name"
        Write-Host "     $_"
        Write-Host "     $($_.InvocationInfo.PositionMessage)"
    }
}
function Assert-Equal($Got, $Want, [string]$What) {
    if ("$Got" -cne "$Want") { throw "$What is '$Got', want '$Want'" }
}
function Assert-Throws([scriptblock]$Body, [string]$Pattern) {
    try { & $Body } catch {
        if ("$_" -notmatch $Pattern) { throw "error '$_' does not match '$Pattern'" }
        return
    }
    throw "expected an error matching '$Pattern'"
}
function Get-Sha256([string]$Path) { return (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant() }

$installer = Join-Path $repo 'install-server.ps1'
$cliInstaller = Join-Path $repo 'internal/api/install-cli.ps1'

$agentInstaller = Join-Path $repo 'internal/api/install-agent.ps1'

foreach ($path in @($installer, $cliInstaller, $agentInstaller, (Join-Path $repo 'install-region-vm.ps1'), (Join-Path $repo 'aven-hyperv-host.ps1'))) {
    Test "syntax and ASCII: $(Split-Path -Leaf $path)" {
        $tokens = $null; $errors = $null
        [Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors) | Out-Null
        if ($errors) { throw ($errors | Out-String) }
        # Windows PowerShell 5.1 reads a script without a BOM in the ANSI code page.
        foreach ($b in [IO.File]::ReadAllBytes($path)) { if ($b -ge 128) { throw 'the script must stay ASCII' } }
    }
}

# Fakes shared by the installer runs. $fake holds their state.
$fake = @{}
function Reset-Fake([string]$Name) {
    $root = Join-Path $temp $Name
    New-Item -ItemType Directory -Path $root | Out-Null
    $env:ProgramData = Join-Path $root 'ProgramData'
    $env:ProgramFiles = Join-Path $root 'ProgramFiles'
    $fake.Clear()
    $fake.Status = ''; $fake.Log = @(); $fake.Ready = $true; $fake.FailAt = ''; $fake.BadChecksum = $false
    $fake.Rules = @(); $fake.NextRule = 1
    $fake.Program = Join-Path $env:ProgramFiles 'Aven'
    $fake.Data = Join-Path (Join-Path $env:ProgramData 'Aven') 'data'
    $fake.Env = Join-Path (Join-Path $env:ProgramData 'Aven') 'aven.env'
}
function Add-Log([string]$Entry) {
    $fake.Log += $Entry
    if ($fake.FailAt -and $Entry -like $fake.FailAt) { throw "fake failure at $Entry" }
}
function Set-Installed([string]$Status) {
    New-Item -ItemType Directory -Force -Path $fake.Program, $fake.Data | Out-Null
    [IO.File]::WriteAllText((Join-Path $fake.Program 'aven-server-windows-amd64.exe'), 'old server')
    [IO.File]::WriteAllText((Join-Path $fake.Program 'railpack.exe'), 'old railpack')
    [IO.File]::WriteAllText((Join-Path $fake.Data 'aven.db'), 'database')
    [IO.File]::WriteAllText((Join-Path $fake.Data 'aven.db-wal'), 'wal')
    [IO.File]::WriteAllLines($fake.Env, [string[]]@("AVEN_DATA=$($fake.Data)", 'AVEN_LISTEN=127.0.0.1:7070'))
    $fake.Status = $Status
    foreach ($name in @('Aven API from local containers', 'Aven HTTP', 'Aven HTTPS', 'Aven wake from local proxy')) { Add-Rule $name | Out-Null }
}
function Add-Rule([string]$DisplayName) {
    $rule = [pscustomobject]@{ Id = $fake.NextRule; DisplayName = $DisplayName }
    $fake.NextRule++
    $fake.Rules += $rule
    return $rule
}
function Get-RuleIds { return ($fake.Rules | ForEach-Object { $_.Id }) -join ' ' }
$overrides = {
    function Assert-Administrator { }
    function Ensure-DockerDesktop { return 'docker.exe' }
    function Wait-AvenReady([string]$EnvFile, [int]$TimeoutSeconds) { Add-Log 'wait'; return $fake.Ready }
    function Invoke-Quiet([string]$Path, [string[]]$Arguments) { Add-Log "docker $Arguments"; $global:LASTEXITCODE = 0 }
    function Start-Sleep { }
    function Get-Service {
        if (-not $fake.Status) { return $null }
        $service = [pscustomobject]@{ Status = $fake.Status }
        $service | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value { param($Status, $Timeout) }
        return $service
    }
    function Stop-Service { Add-Log 'stop'; $fake.Status = 'Stopped' }
    function Start-Service { Add-Log "start $([IO.File]::ReadAllText((Join-Path $fake.Program 'aven-server-windows-amd64.exe')))"; $fake.Status = 'Running' }
    function New-Service([string]$Name, [string]$BinaryPathName, [string]$DisplayName, [string]$StartupType) { Add-Log 'create'; $fake.Status = 'Stopped' }
    function sc.exe { $global:LASTEXITCODE = 0; Add-Log "sc $args"; if ($args[0] -eq 'delete') { $fake.Status = '' } }
    function icacls.exe { $global:LASTEXITCODE = 0; Add-Log "icacls $($args[0])" }
    function Get-NetFirewallRule {
        [CmdletBinding()]param([string]$DisplayName)
        $fake.Rules | Where-Object { $_.DisplayName -eq $DisplayName }
    }
    function Remove-NetFirewallRule {
        [CmdletBinding()]param([Parameter(ValueFromPipeline = $true)]$InputObject)
        process {
            if (-not $InputObject) { return }
            Add-Log "firewall-remove $($InputObject.DisplayName)"
            $fake.Rules = @($fake.Rules | Where-Object { $_.Id -ne $InputObject.Id })
        }
    }
    function New-NetFirewallRule([string]$DisplayName, $Direction, $Action, $Protocol, $LocalPort, $RemoteAddress, $Profile) {
        Add-Log "firewall-add $DisplayName"
        return Add-Rule $DisplayName
    }
    function Get-CimInstance([string]$ClassName, [string]$Filter) {
        switch ($ClassName) {
            'Win32_OperatingSystem' { return [pscustomobject]@{ ProductType = 1; BuildNumber = '26100' } }
            'Win32_Processor' { return [pscustomobject]@{ Architecture = 9 } }
            default { return [pscustomobject]@{ Name = 'AvenServer' } }
        }
    }
    function Invoke-CimMethod {
        param([Parameter(ValueFromPipeline = $true)]$InputObject, [string]$MethodName, $Arguments)
        process { Add-Log "path $($Arguments.PathName)"; return [pscustomobject]@{ ReturnValue = 0 } }
    }
    function New-Asset([string]$Name) {
        return [pscustomobject]@{ name = $Name; browser_download_url = "fake:$Name"; digest = "sha256:$(Get-TextHash "new $Name")" }
    }
    function Get-TextHash([string]$Text) {
        $sha = [Security.Cryptography.SHA256]::Create()
        try { return -join ($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($Text)) | ForEach-Object { $_.ToString('x2') }) } finally { $sha.Dispose() }
    }
    function Invoke-RestMethod([string]$Uri, $Headers) {
        if ($Uri -like '*railpack*') { return [pscustomobject]@{ tag_name = 'v1'; assets = @(New-Asset 'railpack-v1-x86_64-pc-windows-msvc.zip') } }
        $names = 'checksums.txt', 'aven-server-windows-amd64.exe', 'aven-windows-amd64.exe', 'aven-agent-linux-amd64', 'aven-agent-linux-arm64'
        return [pscustomobject]@{ tag_name = 'v9.9.9'; assets = @($names | ForEach-Object { New-Asset $_ }) }
    }
    function Invoke-WebRequest([string]$Uri, [string]$OutFile, [switch]$UseBasicParsing) {
        $name = $Uri.Substring(5)
        $text = "new $name"
        if ($name -eq 'checksums.txt') {
            $text = ('aven-server-windows-amd64.exe', 'aven-windows-amd64.exe', 'aven-agent-linux-amd64', 'aven-agent-linux-arm64' |
                ForEach-Object { "$(Get-TextHash "new $_")  $_" }) -join "`n"
            if ($fake.BadChecksum) { $text = $text -replace '^.{8}', '00000000' }
        }
        [IO.File]::WriteAllText($OutFile, $text)
    }
    function Expand-Archive([switch]$Force, [string]$LiteralPath, [string]$DestinationPath) {
        New-Item -ItemType Directory -Path $DestinationPath | Out-Null
        [IO.File]::WriteAllText((Join-Path $DestinationPath 'railpack.exe'), 'new railpack')
    }
}
$source = [IO.File]::ReadAllText($installer) -replace "`r`n", "`n"
$marker = "`nAssert-Administrator`n"
if (([regex]::Matches($source, $marker)).Count -ne 1) { throw 'install-server.ps1 no longer has exactly one Assert-Administrator call' }
$testInstaller = [scriptblock]::Create($source.Replace($marker, "`n. `$overrides$marker"))
function Read-Program([string]$Name) { return [IO.File]::ReadAllText((Join-Path $fake.Program $Name)) }

try {
    # The functions before the marker have no side effects, so they can be loaded directly.
    $head = $source.Substring(0, $source.IndexOf($marker))
    . ([scriptblock]::Create($head.Substring($head.IndexOf("`nfunction "))))

    Test 'Invoke-Quiet survives stderr output' {
        $shell = (Get-Process -Id $PID).Path
        $out = Invoke-Quiet $shell @('-NoProfile', '-Command', "[Console]::Error.WriteLine('not ready'); 'out'; exit 3")
        Assert-Equal $LASTEXITCODE 3 'exit code'
        Assert-Equal $out 'out' 'output'
    }
    Test 'settings and listen addresses' {
        $file = Join-Path $temp 'settings.env'
        [IO.File]::WriteAllLines($file, [string[]]@('# AVEN_LISTEN=x', 'export AVEN_LISTEN = [::]:8080 ', 'AVEN_LISTEN_UNIX=/tmp/x'))
        Assert-Equal (Get-AvenSetting $file 'AVEN_LISTEN' 'default') '[::]:8080' 'AVEN_LISTEN'
        Assert-Equal (Get-AvenSetting $file 'AVEN_DATA' 'default') 'default' 'AVEN_DATA'
        foreach ($case in @(@(':7070', '127.0.0.1', 7070), @('0.0.0.0:1', '127.0.0.1', 1), @('[::]:8080', '::1', 8080), @('10.0.0.5:7070', '10.0.0.5', 7070))) {
            $endpoint = Get-LocalEndpoint $case[0]
            Assert-Equal $endpoint.Address $case[1] "address of $($case[0])"
            Assert-Equal $endpoint.Port $case[2] "port of $($case[0])"
        }
        Assert-Equal (Get-LocalEndpoint 'nonsense') '' 'endpoint without a port'
    }
    Test 'readiness needs an HTTP answer, also over TLS' {
        Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Net;
using System.Net.Security;
using System.Net.Sockets;
using System.Security.Authentication;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Threading;
public static class TestServer {
    public static X509Certificate2 NewCertificate() {
        using (var key = RSA.Create()) {
            key.KeySize = 2048;
            var request = new CertificateRequest("CN=aven.example.com", key, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1);
            using (var made = request.CreateSelfSigned(DateTimeOffset.Now.AddDays(-1), DateTimeOffset.Now.AddDays(1)))
                return new X509Certificate2(made.Export(X509ContentType.Pfx, "x"), "x");
        }
    }
    // Without an answer the server accepts connections and closes them, like a port bound before the server is up.
    public static TcpListener Start(X509Certificate2 certificate, bool answer) {
        var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        var thread = new Thread(() => {
            while (true) {
                try {
                    using (var client = listener.AcceptTcpClient()) {
                        if (!answer) continue;
                        Stream stream = client.GetStream();
                        if (certificate != null) {
                            var tls = new SslStream(stream);
                            tls.AuthenticateAsServer(certificate, false, SslProtocols.Tls12, false);
                            stream = tls;
                        }
                        var reader = new StreamReader(stream);
                        while (!string.IsNullOrEmpty(reader.ReadLine())) { }
                        var body = Encoding.ASCII.GetBytes("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}");
                        stream.Write(body, 0, body.Length);
                        stream.Flush();
                    }
                } catch (SocketException) { return; } catch (ObjectDisposedException) { return; } catch (Exception) { }
            }
        });
        thread.IsBackground = true;
        thread.Start();
        return listener;
    }
}
'@
        $certificate = [TestServer]::NewCertificate()
        $files = @{}
        foreach ($item in @(@('own', $certificate), @('other', [TestServer]::NewCertificate()))) {
            $files[$item[0]] = Join-Path $temp "$($item[0]).pem"
            [IO.File]::WriteAllText($files[$item[0]], "-----BEGIN CERTIFICATE-----`n$([Convert]::ToBase64String($item[1].RawData, 'InsertLineBreaks'))`n-----END CERTIFICATE-----`n")
        }
        $plain = [TestServer]::Start($null, $true)
        $tls = [TestServer]::Start($certificate, $true)
        $silent = [TestServer]::Start($null, $false)
        try {
            foreach ($address in '127.0.0.1', 'localhost') {
                $endpoint = Get-LocalEndpoint "$($address):$($plain.LocalEndpoint.Port)"
                Assert-Equal (Test-AvenResponds $endpoint '' '') 'True' "HTTP on $address"
                $endpoint = Get-LocalEndpoint "$($address):$($tls.LocalEndpoint.Port)"
                Assert-Equal (Get-TlsStatus $endpoint.Address $endpoint.Port 'aven.example.com' (Get-PemCertificate $files.own)) 200 "HTTPS status on $address"
                Assert-Equal (Test-AvenResponds $endpoint $files.own 'https://aven.example.com') 'True' "HTTPS on $address"
            }
            Assert-Equal (Test-AvenResponds $endpoint $files.other '') 'False' 'HTTPS with another certificate'
            $endpoint = Get-LocalEndpoint "127.0.0.1:$($silent.LocalEndpoint.Port)"
            Assert-Equal (Test-AvenResponds $endpoint $files.own '') 'False' 'an open port without TLS'
            Assert-Equal (Test-AvenResponds $endpoint '' '') 'False' 'an open port without HTTP'
        } finally { foreach ($server in $plain, $tls, $silent) { $server.Stop() } }
    }
    Test 'first install' {
        Assert-Equal (Test-GitOnPath $temp) 'False' 'git before it is installed'
        [IO.File]::WriteAllText((Join-Path $temp 'git.exe'), '')
        Assert-Equal (Test-GitOnPath "nowhere$([IO.Path]::PathSeparator)$temp") 'True' 'git on the PATH'
        Reset-Fake 'first'
        & $testInstaller 6>$null
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'new aven-server-windows-amd64.exe' 'server'
        Assert-Equal (Read-Program 'railpack.exe') 'new railpack' 'railpack'
        Assert-Equal $fake.Status 'Running' 'service'
        $settings = [IO.File]::ReadAllText($fake.Env)
        if ($settings -notmatch 'AVEN_ADMIN_PASSWORD=[0-9a-f]{64}') { throw 'no generated password' }
        $path = '"' + (Join-Path $fake.Program 'aven-server-windows-amd64.exe') + '"'
        if ($fake.Log -notcontains "path $path") { throw 'the service path is not quoted' }
        Assert-Equal $fake.Rules.Count 6 'number of firewall rules'
    }
    Test 'upgrade keeps settings and backs up the database' {
        Reset-Fake 'upgrade'; Set-Installed 'Running'
        & $testInstaller 6>$null
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'new aven-server-windows-amd64.exe' 'server'
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe.prev') 'old server' 'previous server'
        $backups = @(Get-ChildItem -LiteralPath (Join-Path $fake.Data 'backups') | Sort-Object Name)
        Assert-Equal $backups.Count 2 'number of backup files'
        Assert-Equal ([IO.File]::ReadAllText($backups[0].FullName)) 'database' 'database backup'
        if ([IO.File]::ReadAllText($fake.Env) -match 'AVEN_ADMIN_PASSWORD') { throw 'the settings file was rewritten' }
        Assert-Equal (Get-RuleIds) '5 6 7 8 9 10' 'firewall rules'
    }
    Test 'installing after an uninstall backs up the kept database' {
        Reset-Fake 'reinstall'; Set-Installed 'Running'
        & $testInstaller -Uninstall -Yes 3>$null 6>$null
        Assert-Equal $fake.Rules.Count 0 'number of firewall rules after the uninstall'
        & $testInstaller 3>$null 6>$null
        $backups = @(Get-ChildItem -LiteralPath (Join-Path $fake.Data 'backups') | Sort-Object Name)
        Assert-Equal $backups.Count 2 'number of backup files'
        Assert-Equal ([IO.File]::ReadAllText($backups[0].FullName)) 'database' 'database backup'
    }
    Test 'a database in use stops the installation' {
        Reset-Fake 'locked'; Set-Installed 'Running'
        $lock = [IO.File]::Open((Join-Path $fake.Data 'aven.db'), 'Open', 'ReadWrite', 'None')
        try { Assert-Throws { & $testInstaller 3>$null 6>$null } 'is in use' } finally { $lock.Dispose() }
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'old server' 'server'
        Assert-Equal $fake.Log[-1] 'start old server' 'last action'
    }
    Test 'a failed upgrade restores and starts the previous version' {
        Reset-Fake 'rollback'; Set-Installed 'Running'; $fake.FailAt = 'firewall-add Aven wake*'
        Assert-Throws { & $testInstaller 3>$null 6>$null } 'fake failure at firewall-add'
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'old server' 'server'
        Assert-Equal (Read-Program 'railpack.exe') 'old railpack' 'railpack'
        Assert-Equal $fake.Log[-1] 'start old server' 'last action'
        Assert-Equal (Get-RuleIds) '1 2 3 4' 'firewall rules'
    }
    Test 'a failed upgrade does not start a service that was stopped' {
        Reset-Fake 'stopped'; Set-Installed 'Stopped'; $fake.FailAt = 'firewall-add*'
        Assert-Throws { & $testInstaller 3>$null 6>$null } 'fake failure'
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'old server' 'server'
        Assert-Equal $fake.Status 'Stopped' 'service'
    }
    Test 'a bad checksum leaves the running service alone' {
        Reset-Fake 'checksum'; Set-Installed 'Running'; $fake.BadChecksum = $true
        Assert-Throws { & $testInstaller 3>$null 6>$null } 'SHA-256 check failed'
        Assert-Equal $fake.Log.Count 0 'number of actions'
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'old server' 'server'
    }
    Test 'a new version that does not answer is reported and kept' {
        Reset-Fake 'unready'; Set-Installed 'Running'; $fake.Ready = $false
        Assert-Throws { & $testInstaller 3>$null 6>$null } 'did not answer'
        Assert-Equal (Read-Program 'aven-server-windows-amd64.exe') 'new aven-server-windows-amd64.exe' 'server'
    }
    Test 'uninstall keeps settings and data' {
        Reset-Fake 'uninstall'; Set-Installed 'Running'
        [IO.File]::AppendAllText($fake.Env, "AVEN_DOCKER_BIN=$installer`n")
        & $testInstaller -Uninstall -Yes 6>$null
        if (Test-Path -LiteralPath $fake.Program) { throw 'the program directory is left' }
        foreach ($path in @($fake.Env, (Join-Path $fake.Data 'aven.db'))) { if (-not (Test-Path -LiteralPath $path)) { throw "$path was removed" } }
        foreach ($entry in @('stop', 'sc delete AvenServer', 'docker rm -f aven-proxy', 'firewall-remove Aven HTTPS')) {
            if ($fake.Log -notcontains $entry) { throw "missing action: $entry" }
        }
    }
    Test 'uninstall asks first and needs an installation' {
        Reset-Fake 'decline'; Set-Installed 'Running'
        function Read-Host { return 'no' }
        & $testInstaller -Uninstall 6>$null
        Assert-Equal $fake.Log.Count 0 'number of actions'
        Reset-Fake 'absent'
        Assert-Throws { & $testInstaller -Uninstall -Yes 6>$null } 'not installed'
    }

    # The region VM script, with fake Hyper-V commands. $vm records what it does.
    $regionSource = [IO.File]::ReadAllText((Join-Path $repo 'install-region-vm.ps1')) -replace "`r`n", "`n"
    $vm = @{}
    $hyperV = {
        function Assert-Administrator { }
        function Get-CimInstance([string]$ClassName) {
            switch ($ClassName) {
                'Win32_OperatingSystem' { return [pscustomobject]@{ ProductType = $vm.ProductType; OperatingSystemSKU = $vm.Sku } }
                'Win32_Processor' { return [pscustomobject]@{ Architecture = 9; NumberOfLogicalProcessors = 8 } }
                default { return [pscustomobject]@{ TotalPhysicalMemory = 16GB } }
            }
        }
        function Read-Host([string]$Prompt) { if ($Prompt -like 'Type yes*') { return $vm.Answer }; return '' }
        function Get-VMSwitch { return $vm.Switches }
        function Get-NetAdapter([switch]$Physical) { return [pscustomobject]@{ Name = 'Ethernet'; Status = 'Up'; InterfaceDescription = 'NIC' } }
        function New-VMSwitch([string]$Name, [string]$NetAdapterName, [bool]$AllowManagementOS) { $vm.Log += "switch $Name on $NetAdapterName, shared $AllowManagementOS" }
        function New-VM([string]$Name, $Generation, $MemoryStartupBytes, $NewVHDPath, $NewVHDSizeBytes, [string]$SwitchName, $Path) { $vm.Log += "vm $Name on $SwitchName" }
        function Get-VMDvdDrive { return [pscustomobject]@{ ControllerNumber = 0; ControllerLocation = 1 } }
        function Set-VMProcessor { }
        function Set-VMMemory { }
        function Set-VMFirmware { }
        function Set-VMDvdDrive { }
        function Set-VM { }
        function Start-VM { $vm.Log += 'start' }
        if ($vm.HyperV) { function Get-VM { return $null } }
    }
    $region = [scriptblock]::Create($regionSource.Replace($marker, "`n. `$hyperV$marker"))
    function Reset-VM([int]$ProductType, [int]$Sku, [bool]$HyperV) {
        $vm.Clear()
        $vm.ProductType = $ProductType; $vm.Sku = $Sku; $vm.HyperV = $HyperV; $vm.Log = @(); $vm.Answer = 'yes'
        $vm.Switches = [pscustomobject]@{ Name = 'LAN'; SwitchType = 'External'; NetAdapterInterfaceDescription = 'NIC' }
    }
    $vmArguments = @{ VmPath = (Join-Path $temp 'vms'); UbuntuIso = $installer }
    Test 'region VM on Windows Server only' {
        Reset-VM 3 7 $true
        & $region @vmArguments 6>$null
        Assert-Equal ($vm.Log -join '; ') 'vm AvenRegion on LAN; start' 'actions'
        Reset-VM 1 48 $true
        Assert-Throws { & $region @vmArguments 6>$null } 'Docker Desktop'
        Assert-Equal $vm.Log.Count 0 'number of actions'
    }
    Test 'region VM creates a missing external switch only after confirmation' {
        Reset-VM 3 7 $true
        $vm.Switches = [pscustomobject]@{ Name = 'Default Switch'; SwitchType = 'Internal' }
        & $region @vmArguments 6>$null
        Assert-Equal ($vm.Log -join '; ') 'switch AvenExternal on Ethernet, shared True; vm AvenRegion on AvenExternal; start' 'actions'
        $vm.Log = @(); $vm.Answer = 'no'
        Assert-Throws { & $region @vmArguments 6>$null } 'No virtual switch was created'
        Assert-Equal $vm.Log.Count 0 'number of actions'
    }
    if (-not (Get-Command Get-VM -ErrorAction SilentlyContinue)) {
        Test 'region VM explains how to get Hyper-V' {
            Reset-VM 3 7 $false
            Assert-Throws { & $region @vmArguments 6>$null } 'Install-WindowsFeature'
        }
    }

    # The node installer, with a fake docker command. $dk records its arguments.
    $dk = @{}
    $fakeDocker = {
        function Get-CimInstance { return [pscustomobject]@{ ProductType = $dk.ProductType } }
        function Get-Service { if ($dk.Server) { return 'AvenServer' } }
        function Get-Command { return [pscustomobject]@{ Source = 'docker' } }
        function Start-Sleep { }
        function Invoke-RestMethod([string]$Uri, $MaximumRedirection) { $dk.Uri = $Uri; return "#!/bin/sh`necho hi`n" }
        function Get-Date { $dk.Now = $dk.Now.AddSeconds(30); return $dk.Now }
        function Invoke-Docker([string[]]$Arguments) {
            $dk.Log += $Arguments -join ' '
            $global:LASTEXITCODE = 0
            switch ($Arguments[0]) {
                'info' { if (-not $dk.Engine) { $global:LASTEXITCODE = 1; return 'cannot connect' }; return $dk.Engine }
                'volume' { return '/var/lib/docker/volumes/aven-proxy-wake/_data' }
                'run' { $dk.Boot = $env:AVEN_AGENT_BOOT; $dk.Token = $env:AVEN_JOIN_TOKEN }
                'exec' { if (-not $dk.Joins) { $global:LASTEXITCODE = 1 } }
                'inspect' { return $dk.Restarts }
            }
        }
    }
    $agentText = [IO.File]::ReadAllText($agentInstaller) -replace "`r`n", "`n"
    $agentMarker = "`nif (`$Server -notmatch"
    if (([regex]::Matches($agentText, [regex]::Escape($agentMarker))).Count -ne 1) { throw 'install-agent.ps1 changed: no place for the fake commands' }
    $agent = [scriptblock]::Create($agentText.Replace($agentMarker, "`n. `$fakeDocker$agentMarker"))
    function Reset-Docker {
        $dk.Clear()
        $dk.ProductType = 1; $dk.Engine = 'linux'; $dk.Joins = $true; $dk.Restarts = '0'; $dk.Log = @(); $dk.Now = [DateTime]::new(2026, 1, 1)
    }
    $join = @{ Server = 'https://aven.example.com/'; Token = 'abc_-1' }
    Test 'node in Docker Desktop' {
        Reset-Docker
        & $agent @join 6>$null
        $start = @($dk.Log | Where-Object { $_ -like 'run *' })
        Assert-Equal $start.Count 1 'number of containers'
        if ($start[0] -match 'abc_-1' -or $start[0].Contains('"')) { throw "the docker arguments hold the token or a double quote: $start" }
        if (-not $start[0].Contains('-v aven-proxy-wake:/var/lib/docker/volumes/aven-proxy-wake/_data ')) { throw "the socket volume is not mounted: $start" }
        Assert-Equal $dk.Token 'abc_-1' 'token'
        Assert-Equal ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($dk.Boot))) "#!/bin/sh`necho hi`n" 'agent script'
        Assert-Equal $env:AVEN_JOIN_TOKEN '' 'token left in the environment'
        Assert-Equal $dk.Uri 'https://aven.example.com/agent-container.sh' 'script address'
    }
    Test 'node installer explains what is missing' {
        foreach ($case in @(@('ProductType', 3, 'Windows Server'), @('Server', $true, 'already runs the Aven server'), @('Engine', '', 'not running'), @('Engine', 'windows', 'Switch to Linux containers'))) {
            Reset-Docker
            $dk[$case[0]] = $case[1]
            Assert-Throws { & $agent @join 6>$null } $case[2]
            if ($dk.Log -like 'run *') { throw "a container was started: $($case[2])" }
        }
        Assert-Throws { & $agent -Server 'http://aven.example.com' -Token 'x' 6>$null } 'https:// URL'
    }
    Test 'node installer reports a failed join and restarts' {
        Reset-Docker; $dk.Joins = $false
        Assert-Throws { & $agent @join 6>$null } 'did not join'
        Assert-Equal $dk.Log[-1] 'rm -f aven-agent' 'last action'
        Reset-Docker; $dk.Restarts = '3'
        Assert-Throws { & $agent @join 6>$null } 'does not run steadily'
    }

    $cli = [scriptblock]::Create([IO.File]::ReadAllText($cliInstaller))
    $web = @{ Files = @(); Body = 'cli'; Sum = '' }
    function Invoke-RestMethod([string]$Uri, $MaximumRedirection) {
        if ($Uri -like '*.sha256') { return "$($web.Sum)  file`n" }
        return [pscustomobject]@{ files = @($web.Files | ForEach-Object { [pscustomobject]@{ name = $_ } }) }
    }
    function Invoke-WebRequest([string]$Uri, [string]$OutFile, [switch]$UseBasicParsing, $MaximumRedirection) {
        $web.Uri = $Uri
        [IO.File]::WriteAllText($OutFile, $web.Body)
    }
    $plain = Join-Path $temp 'plain'
    [IO.File]::WriteAllText($plain, 'cli')
    $web.Sum = Get-Sha256 $plain
    $env:PROCESSOR_ARCHITEW6432 = ''
    $cliDir = Join-Path $temp 'cli'

    Test 'CLI install and update' {
        $env:PROCESSOR_ARCHITECTURE = 'AMD64'
        $web.Files = 'aven-linux-amd64', 'aven-windows-amd64.exe', 'aven-windows-arm64.exe'
        foreach ($round in 1..2) { & $cli -Server 'https://aven.example.com/' -Dir $cliDir -NoPath 6>$null }
        Assert-Equal $web.Uri 'https://aven.example.com/downloads/aven-windows-amd64.exe' 'download'
        Assert-Equal ((Get-ChildItem -LiteralPath $cliDir | ForEach-Object { $_.Name }) -join ' ') 'aven.exe' 'files'
    }
    Test 'CLI on ARM64 prefers the native build and falls back to x64' {
        $env:PROCESSOR_ARCHITECTURE = 'ARM64'
        & $cli -Server 'https://aven.example.com' -Dir $cliDir -NoPath 6>$null
        Assert-Equal $web.Uri 'https://aven.example.com/downloads/aven-windows-arm64.exe' 'download'
        $web.Files = @('aven-windows-amd64.exe')
        & $cli -Server 'http://localhost:7070' -Dir $cliDir -NoPath 6>$null
        Assert-Equal $web.Uri 'http://localhost:7070/downloads/aven-windows-amd64.exe' 'fallback download'
    }
    Test 'CLI refuses bad checksums and plain HTTP' {
        $web.Body = 'tampered'
        Assert-Throws { & $cli -Server 'https://aven.example.com' -Dir $cliDir -NoPath 6>$null } 'checksum mismatch'
        Assert-Equal ([IO.File]::ReadAllText((Join-Path $cliDir 'aven.exe'))) 'cli' 'installed file'
        Assert-Equal @(Get-ChildItem -LiteralPath $cliDir).Count 1 'number of files'
        foreach ($url in 'http://aven.example.com', 'http://localhost.example.com', 'https://a b', "https://a';x") {
            Assert-Throws { & $cli -Server $url -Dir $cliDir -NoPath 6>$null } 'https:// URL'
        }
    }
    # This one changes the user PATH, so it only runs on a disposable CI machine.
    if ($env:CI -and $env:OS -eq 'Windows_NT') {
        Test 'CLI adds its directory to the user PATH once' {
            $web.Body = 'cli'
            $before = [Environment]::GetEnvironmentVariable('Path', 'User')
            foreach ($round in 1..2) { & $cli -Server 'https://aven.example.com' -Dir $cliDir 6>$null }
            $entries = @([Environment]::GetEnvironmentVariable('Path', 'User') -split ';' | Where-Object { $_ -eq $cliDir })
            Assert-Equal $entries.Count 1 'number of PATH entries'
            [Environment]::SetEnvironmentVariable('Path', $before, 'User')
        }
    }
} finally {
    foreach ($name in $savedEnv.Keys) { [Environment]::SetEnvironmentVariable($name, $savedEnv[$name]) }
    Remove-Item -Recurse -Force -LiteralPath $temp -ErrorAction SilentlyContinue
}
if ($script:failed) { Write-Host "$($script:failed) test(s) failed"; exit 1 }
Write-Host 'all tests passed'
exit 0
