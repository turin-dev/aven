---
title: Upgrade Aven
description: Move to a new version while your apps keep running.
---

This is a real upgrade from v0.5.0 to v0.5.1. The dashboard is unavailable for a moment while ==the app containers keep running==.

```video upgrade
# From v0.5.0 to v0.5.1
0:01 Copy the encryption key
0:09 Run the installer again
0:14 Review the summary and upgrade
0:23 Check the app and the backup
```

## 1. Prepare

Read the upgrade notes in the [changelog](https://github.com/turin-dev/aven/blob/main/CHANGELOG.md) and copy the encryption key. The installer copies the database but not `master.key`.

```sh
sudo -i
```

```sh
cp -p /var/lib/aven/master.key ~/master.key
```

Keep a copy of the key outside the server too.

## 2. Run the installer again

```sh
curl -fsSL https://install.aven.turin.my | sh
```

Your settings file stays as it is. The database is copied to `/var/lib/aven/backups` and the previous server binary is kept as `/usr/local/bin/aven-server.prev`.

Agents on your other nodes update themselves after the main server restarts.

> If you are upgrading from a version before 0.5.0, read the [Keel migration steps](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md#upgrading-from-keel) first.

## 3. Check

```sh
systemctl is-active aven-server
docker ps
```

## Go back

==Restore the server binary and the database together==. If the new version changed the database, the previous binary alone may not start. Follow the order in [Backups and upgrades](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md#8-backups-and-upgrades).

If you manage Aven as a service on its own canvas, [deploy the aven-server service](https://github.com/turin-dev/aven/blob/main/docs/aven-on-aven.md) instead of running the script.
