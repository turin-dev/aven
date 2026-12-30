# Windows PC as a node

[Documentation index](overview.md) · [한국어](windows-node.ko.md)

A Windows 10 or 11 PC can join an existing Aven server as a node. The agent, the proxy and your apps run as Linux containers in Docker Desktop. For Windows Server, which Docker Desktop does not support, see the [Hyper-V guide](windows-hyperv-region.md). To run the main Aven server itself on Windows, see [Native Windows host](windows-native.md).

## Connect the PC

1. Install [Docker Desktop](https://docs.docker.com/desktop/setup/install/windows-install/), for example with `winget install Docker.DockerDesktop`. Start it and keep it on Linux containers.
2. In *Admin → Server nodes → Add node*, choose **Windows (Docker Desktop)** and create the command.
3. Run the command in PowerShell on the PC. Administrator rights are not needed.
4. In Docker Desktop's settings, turn on starting at sign-in. Turn off automatic sleep in Windows.

The PC must reach the Aven server over HTTPS. The node's proxy uses ports 80 and 443. To serve apps to the internet, forward TCP 80 and 443, and UDP 443 for HTTP/3, to the PC in your router, and allow them in Windows Firewall if it asks.

## How it runs

The container `aven-agent` uses Docker's socket, the host network and PID namespace of Docker Desktop's Linux VM, and runs privileged. It therefore controls everything in Docker Desktop. The node's identity and the agent binary are in the volume `aven-agent`. The agent updates itself when the Aven server is updated and goes back to the previous version when an update does not connect.

- Logs: `docker logs aven-agent`
- Repair or recreate the container: run a new command from *Add node*. The node keeps its identity, and the new token is not used.
- Remove: remove the node in Aven, then run `docker rm -f aven-agent aven-proxy` and `docker volume rm aven-agent`.

## Limits

- The node is offline while the PC is off or asleep, or before anyone has signed in, because Docker Desktop starts at sign-in.
- CPU, memory and disk figures are those of Docker Desktop's Linux VM. Change its limits in Docker Desktop's settings, or in `.wslconfig` with the WSL 2 backend.
- Per-domain IPv6 addresses are not available.
