---
title: Volumes
description: Keep files on disk across deployments.
---

==Files written inside a container are gone after the next deployment==. Store data that has to stay, such as uploads, in a volume.

```try /?project=prj_demo&env=env_prod
# Attach a volume to a service
- Select **Add** and choose **Volume** at the bottom. => open new=volume
- Choose **storefront**, check the path `/data` and press Enter. => call POST /volumes
```

The volume is mounted from the next deployment. Your app can then write files under `/data`.

## Before you use a volume

- A service with a volume is briefly unavailable during a deployment. The old container stops before the new one starts.
- The volume lives on the node that runs the service. Make a [backup](backups.md) before you move the service to another node.
- Database services get a volume automatically.

If several replicas need the same uploaded files, S3-compatible storage is a better fit. Create it with **Add → Bucket**.

## Capacity alerts

Set a size limit on a volume to get an event at 90% and at 100%. ==The limit does not block writes==, so set up [alerts](alerts.md) as well.

## When the app cannot write

A container that does not run as root may lack permission to write to the mount path. Check it in the [shell](debugging.md).

```sh
ls -ld /data
```
