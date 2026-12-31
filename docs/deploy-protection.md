# Deploy protection

Each environment can require an approval before a deployment starts, block deployments during weekly freeze windows, or both. Set it under **Project settings → Environments → Deploy protection**. Only project admins can change it. An environment without these settings deploys as before.

## What it applies to

Every new deployment of a service in the environment goes through the same check, whatever started it. That includes manual deploys, redeploys, `aven up`, GitHub pushes and pull requests, [GitLab, Gitea and Forgejo pushes, deploy webhooks](git-webhooks.md), image updates, variable changes, config files (`aven config`), environment sync, templates, Compose stacks, node drains, and updates of Aven itself.

Restarting, scaling, stopping and waking a service do not create a deployment and are not held back. A new environment, including a pull request preview or a copy of a protected environment, starts without protection.

## Waiting deployments

A held deployment has the status `waiting`. It can wait for several reasons at once, and each one is tracked separately.

| Reason | Ends when |
| --- | --- |
| `ci` | every known workflow run and check suite of the commit has finished without a failure ([Wait for CI](api-v1.md#wait-for-ci)). For GitLab and Gitea, every known [pipeline or workflow run](git-webhooks.md#wait-for-ci) |
| `approval` | a project admin approves the deployment |
| `freeze` | the freeze window ends, or a project admin overrides it |
| `status_check` | Aven can read the deployment's settings again. The cause is in the server log |

The deployment is queued only when no reason is left. A CI success alone never starts a deployment that still needs an approval. Before queueing, Aven also repeats the checks made when the deployment was requested. If a server admin has blocked deploys, or the project or service is suspended, the deployment ends as `skipped` with that reason. The conditions are checked once more when the deployment leaves the queue.

Waiting deployments are stored in the database, so they survive a server restart. Aven checks them again at startup and every 30 seconds. During maintenance with webhooks paused, deployments that a webhook requested keep waiting until it ends, unless an approval or a freeze override releases them.

A newer deployment of the same service replaces one that is still waiting, even if the older one was already approved. Stopping the service cancels it.

## Approving

The Deployments tab and **Project settings → Environments** show who requested each waiting deployment and what it changes. A project admin approves or rejects it there, with `aven approve` and `aven reject`, or through the API. An admin may approve their own deployment.

An approval covers exactly what was reviewed.

- **Commit.** A deployment requested without a commit, such as a manual deploy, is pinned to the current head of the branch when it is requested. Later pushes do not change it. If Aven cannot read the repository at that moment, the deployment cannot be approved until it can.
- **Settings and variables.** These are captured when the deployment is requested. If a shared variable or another service's variable that it references changes afterwards, the approval is withdrawn and has to be given again. If that happens while the approved deployment is already building, the deployment fails and has to be requested again.

Two things are outside the approval. An image tag such as `nginx:latest` is approved by name, so use a digest if the content must not change. Domains and networking settings take effect without a deployment.

Turning the setting off does not release deployments that are already waiting for a decision. Approve or reject them.

## Freeze windows

A window has one or more start days, a start time and an end time in the environment's timezone. An end time at or before the start time means the next day, so Friday 22:00 to 06:00 ends on Saturday morning. The same start and end time means 24 hours. Daylight saving time is taken into account, and windows that touch or overlap count as one freeze. For a whole weekend, combine for example Friday 18:00–00:00, Saturday and Sunday 00:00–00:00, and Monday 00:00–08:00.

A deployment that is already running when a freeze starts is finished.

To deploy during a freeze, a project admin overrides it for one deployment and has to give a reason. The override is written to the audit log and is valid only until that freeze ends.

## Rollbacks

Rollbacks are the way out of an incident, so freeze windows do not hold them back. If the environment requires approval, a rollback to a deployment that was approved in this environment starts immediately. A rollback to a deployment that was never approved, for example one from before the setting was turned on, needs an approval. The service's variables are restored only when the rollback is released.

A redeploy is treated like any other deployment.

## Database operations

PostgreSQL upgrades and connection pooling, point-in-time recovery, and high-availability changes consist of several deployments, and stopping halfway would leave the database down. They are checked once, when they start. If the environment requires approval, only a project admin can start one, and that counts as the approval. During a freeze they cannot be started. Automatic failover and recovery always run.

An image update of a database stops it and backs up its volume before the deployment is created. If that deployment has to wait, the previous container runs again until it is released. Changes made in between are not in that backup.

Restoring a volume backup restarts the previous container with the restored data if the redeploy has to wait.

## Compose stacks

Services of a stack start in dependency order, also when they have to wait for an approval or a freeze. You can approve them in any order: a service starts only after the services it depends on are live. If one of those is rejected or fails, the services that depend on it are skipped.

## Notifications and audit

Event kinds for [notification channels](api-v1.md) are `deploy.approval_required`, `deploy.approved`, `deploy.rejected`, `deploy.frozen`, `deploy.freeze_overridden` and `environment.protection_updated`. Waiting for CI stays `deploy.waiting`. Approval requests are part of the default in-app notifications. Setting changes, approvals, rejections and overrides are also written to the audit log.
