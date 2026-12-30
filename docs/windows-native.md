# Native Windows host

[Documentation index](overview.md) · [한국어](windows-native.ko.md) · [Linux self-hosting](self-hosting.md)

For a Hyper-V Ubuntu region node on Windows Server, see the [Windows Server Hyper-V region guide](windows-hyperv-region.md).

Aven can run as a native Windows executable and Windows service. The supported setup is x64 Windows 10 22H2 (build 19045) or Windows 11 23H2 (build 22631) and later, with Docker Desktop switched to **Linux containers**. Aven itself runs on Windows; Docker Desktop runs the Linux container engine in its configured VM backend.

> Windows Server editions are not supported by this installer. Docker Desktop is not supported on Windows Server, and Aven needs a Linux Docker engine for its proxy and app containers.

## Install

If Docker Desktop is missing, the installer downloads the official x64 installer, verifies its signature, and installs it for all users. It then starts Docker Desktop and waits for the Linux engine. Accept Docker's license agreement in its window if prompted. If Docker Desktop requests a Windows restart, restart and rerun the Aven install command. Run PowerShell as Administrator, then:

```powershell
Invoke-WebRequest https://github.com/turin-dev/aven/releases/latest/download/install-server.ps1 -OutFile .\install-server.ps1
powershell -ExecutionPolicy Bypass -File .\install-server.ps1 -PublicUrl https://aven.example.com -BaseDomain example.com
```

Deploying from Git repositories also needs [Git for Windows](https://git-scm.com/download/win) installed for all users, because the service runs as SYSTEM: `winget install --id Git.Git --scope machine`, then restart Windows. The installer warns when it is missing.

Omit `-PublicUrl` and `-BaseDomain` for a local first run. The installer downloads Aven release assets and verifies their SHA-256 hashes, downloads the Windows Railpack build, creates the `AvenServer` service, and configures restart-on-failure. It keeps settings in `%ProgramData%\Aven\aven.env`, data in `%ProgramData%\Aven\data`, and logs in `%ProgramData%\Aven\logs\aven-server.log`.

The first install generates an admin password unless `-AdminPassword` is supplied. Save the generated password shown at the end. The dashboard is available at the configured public URL; without one, open `http://localhost:7070` on the host.

To install a specific release or upgrade, run the same command with `-Version vX.Y.Z`. Existing settings and data are preserved. Before an upgrade that encrypts stored variables, the installer warns you to copy `master.key` and waits 30 seconds so you can stop it with Ctrl+C. The installer stops the service, copies the database to `%ProgramData%\Aven\data\backups\aven-pre-upgrade-<time>.db` and keeps the old server as `aven-server-windows-amd64.exe.prev` in `%ProgramFiles%\Aven`. If a step fails before the new version starts, it puts the old files back and starts the old version again. After the start it waits up to 3 minutes for Aven to answer and shows the end of the log if it does not. It does not go back by itself at that point, because the new version may already have changed the database.

Edit `aven.env`, then apply changes with:

```powershell
Restart-Service AvenServer
Get-Content "$env:ProgramData\Aven\logs\aven-server.log" -Wait
```

`aven-server.log` is rotated at 20 MB. The five previous files are kept as `aven-server.log.1` (newest) to `aven-server.log.5`.

The installer allows inbound TCP 80 and 443 plus UDP 443 for QUIC, and limits the proxy-to-server route, trace receiver, and app-wake ports (7071, 4318, 5381) to local subnets; each of them refuses requests without its secret header or token. The plain-HTTP dashboard port (7070) listens on loopback (`127.0.0.1`) only. If an older install's `aven.env` still has `AVEN_LISTEN=0.0.0.0:7070`, change it to `127.0.0.1:7070` and restart the service. If you enable TCP proxying, also allow the configured public port range (20,000–29,999 by default) in Windows Firewall and your network firewall. Configure public DNS for the dashboard and wildcard service domain as described in the [self-hosting guide](self-hosting.md).

## Uninstall

In an elevated PowerShell window:

```powershell
powershell -ExecutionPolicy Bypass -File .\install-server.ps1 -Uninstall
```

This removes the `AvenServer` service, `%ProgramFiles%\Aven`, the Aven firewall rules and the `aven-proxy` container. Settings, the database, `master.key`, app containers, volumes and Docker Desktop stay, and app containers keep running. Add `-Yes` to skip the confirmation. Running the installer again continues with the kept settings and data. To delete them as well, back up `master.key` and the database first, then delete `%ProgramData%\Aven` yourself.

## Windows-specific limits

- Workloads must use Linux container images. The Windows service connects to Docker Desktop through its named pipe.
- Windows cannot read the Linux container host's `/proc`, so app ports are detected with a short-lived container that joins the app container's network. It checks up to two replicas and keeps the result for 20 seconds.
- Host-level IPv6 assignment, outbound IPv6 enforcement, private mesh, and the Unix-socket edge engine are unavailable on this host.
- Aven's self-hosted container upgrade flow does not apply to the native Windows service. Upgrade the executable with this installer.

For full Linux networking and Windows Server deployments, run Aven on a Linux Docker host.
