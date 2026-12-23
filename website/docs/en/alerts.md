---
title: Alerts
description: Hear about failed deployments and high usage in Discord, Slack or email.
---

Alerts have two parts. Rules decide when to notify you, and channels decide where the message goes.

```try /observability/
# Create a CPU alert
- Under Alert rules, select **Add rule** and **Save** it with the default values. => call POST /alert-rules
- Select the gear at the bottom left and open **Notification channels**. => open section=notifications
```

## Create a channel

Choose a type under **Settings → Notification channels → Add channel**.

| Type | What you need |
| --- | --- |
| Discord, Slack | A webhook URL created in the channel |
| Webhook | An https address that accepts JSON |
| Email | SMTP configured on the server and the recipients |

Then send a test message with the paper plane button.

## Events to start with

==Begin with what needs action right away==. With too many messages you miss the important ones.

- Failed deployments and crashes
- Failed backups
- Lost connections to nodes
- Volumes over their limit
- Metric alerts

## Write a good rule

==A duration keeps short spikes quiet==. For example, notify when CPU stays above 80% for two minutes. You get another message when the value returns to normal.

## Verify a webhook

If you set a signing key, requests carry an `X-Aven-Signature` header. Compute the same value from the body and compare.

```js
const expected = 'sha256=' + createHmac('sha256', secret).update(rawBody).digest('hex')
const valid = signature.length === expected.length
  && timingSafeEqual(Buffer.from(signature), Buffer.from(expected))
```
