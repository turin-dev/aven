---
title: Install on a server
description: Install Aven on one Linux server and sign in to the dashboard.
---

This is a real installation of v0.5.1 on a new Ubuntu 24.04 server. Waiting time has been shortened.

```video install
# From an empty server to a dashboard address
0:01 Open a root shell
0:02 Run the installer
0:07 Choose the main server
0:09 Let it install Docker
0:11 Set the dashboard address and password
0:17 Review the checks and the summary
0:22 Installing
1:02 Read your address and password
```

## What you need

- A Linux server, amd64 or arm64, with systemd
- At least 1 GiB of memory and 10 GiB of free disk space is recommended. The installer stops at its checks below 512 MiB of memory or 2 GiB of disk space.
- Ports 80 and 443 free
- A domain, if you want a public address. You can install without one.

If Docker is missing, the installer offers to install it.

## 1. Create DNS records

If you have a domain, point two records at the server's public IP before you install.

| Name | Type | Used for |
| --- | --- | --- |
| `aven.example.com` | A or AAAA | The dashboard |
| `*.example.com` | A or AAAA | Addresses generated for services |

To start without a domain, skip this step. You can add one later.

## 2. Run the installer

Connect to the server, ==open a root shell and run the installer==.

```sh
sudo -i
```

```sh
curl -fsSL https://install.aven.turin.my | sh
```

> Use a root shell. When a regular user runs the script on Ubuntu 24.04, it can stop with the error "the installer runs in the background".

The script asks for a language, the role of the server, the dashboard address and an admin password. Choose **Main server** for your first server. ==Nothing on the server changes until you accept the summary== at the end.

## 3. Sign in

The installer finishes by printing the dashboard address and the password. The email is `admin@local`.

If you installed without a domain, open a tunnel from your computer and go to http://localhost:7070.

```sh
ssh -L 7070:localhost:7070 root@your-server
```

After signing in, finish the remaining items in **Admin → Owner · Setup**. They cover your personal account and two-factor authentication.

## If something goes wrong

- **A port is already in use.** Stop the web server that uses port 80 or 443 and run the installer again.
- **HTTPS does not work.** Check that DNS points at the server and that your cloud firewall allows ports 80 and 443.
- **The dashboard does not open.** Read the server log.

```sh
journalctl -u aven-server -n 50 --no-pager
```

The [self-hosting guide](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md) covers unattended installs and every option.
