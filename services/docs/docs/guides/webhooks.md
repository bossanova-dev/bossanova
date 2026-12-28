---
title: Webhooks
description: Send a message to Slack, to Discord or to your own server when a session changes.
slug: /guides/webhooks
---

A webhook tells another program what happens in your sessions: checks failed, a pull request was merged, something is ready for review.

Webhooks need [Bossanova Cloud](/computers/plans). Only an owner of the organization can set them up, and an organization can have 20.

<Screenshot src="webhooks" alt="The list of webhooks, with the address and the events of each" />

## Post to Slack {#slack}

1. In Slack, make an app for your workspace and turn on **Incoming Webhooks**. Pick a channel and copy the address. It starts with `https://hooks.slack.com/`.
2. In Bossanova, open **Settings**, **Webhooks** and choose **New webhook**.
3. Paste the address, and choose **Slack** under **Format**.
4. Tick what you want to hear about, and choose **Create webhook**.
5. Open it again and choose **Test**.

The message links to the pull request and to the session. Anyone who has a Slack address can post to that channel, so keep it private.

**Discord** works the same way. Choose **Discord** as the format.

```bash
boss webhook add https://hooks.slack.com/services/T000/B000/XXXX --format slack \
  --event session.failing --event session.merged
```

## Events {#events}

| Event              | When                                                   |
| ------------------ | ------------------------------------------------------ |
| `session.working`  | The agent started to work                              |
| `session.passing`  | The checks passed                                      |
| `session.failing`  | The checks failed                                      |
| `session.conflict` | The pull request can't be merged because of a conflict |
| `session.rejected` | A reviewer asked for changes                           |
| `session.ready`    | It is ready for review                                 |
| `session.merged`   | The pull request was merged                            |
| `session.closed`   | It was closed without a merge                          |

You get an event when something changes, not while it stays the same. Archived sessions send none.

### Whose sessions {#scope}

If your organization [shares its sessions](/guides/organizations#share), a webhook gets all of them. If not, it gets only the sessions of whoever made it, and only they see it.

## What is sent {#content}

Normally it doesn't include the title of the session or the name of the branch, because those are [encrypted](/reference/privacy). **Full content** adds both. They then pass through our server unencrypted and are kept until the message is delivered, so Bossanova asks you first.

An agent can't turn on full content. Use the app, or `boss webhook edit <webhook-id> --content full`.

## Send to your own server {#server}

Choose **Raw JSON**. The address has to start with `https` and be reachable from the internet.

<Screenshot src="webhook" alt="A webhook with its address, format, content and events" />

```json
{
  "id": "evt_sample_passing",
  "type": "session.passing",
  "created_at": "2026-10-06T12:00:00Z",
  "is_test": false,
  "organization_id": "org_sample",
  "data": {
    "session": {
      "id": "sess_sample",
      "repo_id": "repo_sample",
      "url": "https://app.bossanova.dev/sessions/sess_sample",
      "repo_display_name": "acme/storefront",
      "repo_origin_url": "https://github.com/acme/storefront.git",
      "base_branch": "main",
      "pr_number": 42,
      "pr_url": "https://github.com/acme/storefront/pull/42",
      "state": "ready_for_review",
      "display_status": "passing",
      "display_label": "✓ passing",
      "is_ready": false,
      "updated_at": "2026-10-06T12:00:00Z"
    },
    "previous": {
      "state": "awaiting_checks",
      "display_status": "checking",
      "display_label": "checking",
      "is_ready": false
    }
  }
}
```

- Before there is a pull request, `pr_number` is `0` and `pr_url` is empty.
- `previous` is missing when we don't know the state before.
- Full content adds `title` and `branch_name` to `session`.

| Header                      | What it holds                                                  |
| --------------------------- | -------------------------------------------------------------- |
| `X-Bossanova-Event`         | The event, such as `session.passing`                           |
| `X-Bossanova-Event-Id`      | The same as `id` in the body                                   |
| `X-Bossanova-Delivery`      | One event for one webhook. It stays the same when we try again |
| `X-Bossanova-Test`          | `true` for a test                                              |
| `X-Bossanova-Signature-256` | The signature, `sha256=` and 64 characters                     |

### Check the signature {#signature}

It proves that the message is from us. You see the secret once, when you make the webhook. The signature is the HMAC-SHA256 of the body with that secret, the same way GitHub does it. Use the body exactly as it arrived, before you parse it.

<Tabs groupId="language">
<TabItem value="node" label="Node.js" default>

```js
import { createHmac, timingSafeEqual } from 'node:crypto'

export function isFromBossanova(secret, rawBody, header) {
  const expected = Buffer.from(
    'sha256=' + createHmac('sha256', secret).update(rawBody).digest('hex'),
  )
  const received = Buffer.from(header ?? '')
  return expected.length === received.length && timingSafeEqual(expected, received)
}
```

In Express, use `express.raw({ type: 'application/json' })` on that route, so `req.body` is the raw body.

</TabItem>
<TabItem value="python" label="Python">

```python
import hashlib
import hmac


def is_from_bossanova(secret: str, raw_body: bytes, header: str | None) -> bool:
    digest = hmac.new(secret.encode(), raw_body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(f"sha256={digest}".encode(), (header or "").encode())
```

In Flask, the raw body is `request.get_data()`. In Django, it is `request.body`.

</TabItem>
<TabItem value="go" label="Go">

```go
func isFromBossanova(secret string, rawBody []byte, header string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(header))
}
```

</TabItem>
</Tabs>

Test your code with the secret `Jefe` and the body `what do ya want for nothing?`, without a line break at the end. The header has to be:

```text
sha256=5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843
```

### Answer quickly {#retries}

Answer with any `2xx` within 10 seconds, and do slow work afterwards.

- After a timeout, a `408`, a `429` or a `5xx`, we try again: after 1 minute, 5 minutes, 30 minutes, 2 hours and 6 hours. Then we give up.
- Any other answer counts as a failure right away. We don't follow redirects.

### Expect repeats {#repeats}

The same event can arrive twice, and a newer one can arrive before an older one. Remember the `id`s you have handled, and compare `updated_at` before you overwrite something newer.

## Test it {#test}

<CommandTabs
chat="send a test event to our Slack webhook"
cli="boss webhook test <webhook-id> session.failing"
mcp="test_session_webhook"
mcpArgs={`{
  "webhook_id": "<webhook-id>",
  "event_type": "session.failing"
}`}
api="SendSessionWebhookTestEvent"
/>

A test is sent once, even to a webhook that is turned off. You can send 10 a minute.

## See what was sent {#deliveries}

Open the webhook and look under **Deliveries**. Each entry shows what we sent and what your server answered. They are kept for 30 days.

<CommandTabs
chat="which webhook messages failed today?"
cli={`boss webhook deliveries <webhook-id> --status failed
boss webhook delivery <delivery-id>`}
mcp="list_session_webhook_deliveries"
mcpArgs={`{
  "webhook_id": "<webhook-id>",
  "status": "failed"
}`}
api="ListSessionWebhookDeliveries"
/>

## Change it {#change}

```bash
boss webhook edit <webhook-id> --event session.failing --event session.merged
boss webhook edit <webhook-id> --disable
boss webhook rotate-secret <webhook-id>
boss webhook rm <webhook-id> --yes
```

`--event` replaces the whole list. If you turn a webhook off or change its address, messages that are still waiting are dropped. After you change the secret, even waiting messages use the new one, so let your server accept both for a while.

Agents get the webhook tools only from [our hosted MCP server](/guides/mcp#hosted).
