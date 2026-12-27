---
title: Backup and restore
description: Back up a database and return it to a chosen moment.
---

==The data of your services and the data of Aven itself need separate backups==. Start with a database.

```try /?project=prj_demo&env=env_prod&svc=svc_pg
# Back up a database
- Open the **Backup** tab. => open tab=backups
- Select the **Backup** button under Volume backups. It saves the current state. => call POST /volumes/*/backups
- Scroll down to **Point-in-time recovery** and find the range you can restore. Select the number on the left to mark this step as done.
```

## Three ways to back up data

| Method | What it stores | Use it to |
| --- | --- | --- |
| Volume backup | A snapshot of the whole disk | Return a service to an earlier state |
| Database backup | A dump file | Move data to another database service |
| Point-in-time recovery | A continuous record of changes | Go back to just before a mistake |

Point-in-time recovery works for PostgreSQL and MySQL. Restore into a new service to check the data without touching the original.

```sh
aven pitr restore --at 30m
```

This restores the state of 30 minutes ago into a new service.

> Backups kept on the same server are lost with it. Add S3-compatible storage as a backup destination.

## Back up Aven itself

Users, projects and variables are in `/var/lib/aven` on the main server. You can download a copy from **Admin → Owner · DB backups**.

Copy the encryption key, `master.key`, separately and keep it somewhere safe. ==Without it, the secrets in a backup cannot be decrypted==.

```sh
sudo cp -p /var/lib/aven/master.key /safe/place/master.key
```

## Practise a restore

A backup you have never restored is hard to trust. Once a month, restore one into a new service and check the data.
