The API reaches every computer that is signed in to your account, the same way the web app does. Every method is a `POST` with a JSON body, so `curl` is enough to try one.

## Make your first request

1. In the web app, open **Settings**, then **Security & access**, and make an API token. Pick the organization and the permissions it needs. For this example, choose `sessions:read`.
2. Copy the token. Bossanova shows it once.
3. Ask for your sessions:

```bash
export BOSSANOVA_TOKEN="boss_pat_…"

curl https://orchestrator.bossanova.dev/bossanova.v1.OrchestratorService/ProxyListSessions \
  -H "Authorization: Bearer $BOSSANOVA_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -H "Bossanova-Version: {{version}}" \
  -d '{}'
```

You get back a JSON object with your sessions in it.

## What to know before you build on it

- **Your computers have to be awake.** Sessions, chats, notes and repositories live on them, and the API passes your call along. The name of such a method starts with `Proxy`. If the computer is offline, the call fails with `unavailable`.
- **Pin a version.** Send `Bossanova-Version` with every request. Without it you get the oldest version. The [API changelog](/reference/api-changelog) lists what each one changed.
- **Tokens carry only the permissions you picked.** A call that needs another one fails with `permission_denied` and names the permission.

## Approved devices {#approved-devices}

Bossanova encrypts what you and your agents write, and each computer takes orders only from devices you approved. That is on by default. An API token is not a device, so on its own it can do less than you might expect:

| A token alone can                                                                                        | A computer refuses                                        |
| -------------------------------------------------------------------------------------------------------- | --------------------------------------------------------- |
| List sessions, chats, repositories, agents and accounts, with their names, states and pull request links | Starting a session, sending a message, merging, archiving |
| Read check results and statuses                                                                          | Reading transcripts, notes and cron jobs                  |
| Read and change organizations, session webhooks and your list of computers                               | Changing repositories, cron jobs, accounts or settings    |

Each method below that needs one says so. A refused call fails with `failed_precondition` and the message "Verify this device in Security settings". You have three ways to make such a call:

- **Use the [hosted MCP server](/guides/mcp#hosted).** It has a device of its own that you approve once. This is the easiest way for a bot.
- **Run [`boss`](/reference/cli) on a computer you have approved.** Add `--remote` to reach your other computers.
- **Turn the requirement off on one computer** with `boss settings --no-encryption-required` on that computer. Anyone holding a token with the right permissions, and Bossanova's servers, could then act on it.

## Errors

An error has an HTTP status and a JSON body with a `code` and a `message`:

```json
{ "code": "not_found", "message": "session not found" }
```

| Code                  | Status | What to do                                                                       |
| --------------------- | ------ | -------------------------------------------------------------------------------- |
| `invalid_argument`    | 400    | Fix the field the message names.                                                 |
| `unauthenticated`     | 401    | The token is wrong, revoked or missing.                                          |
| `permission_denied`   | 403    | Make a token with the permission the message names.                              |
| `not_found`           | 404    | The id is wrong, or belongs to another account.                                  |
| `failed_precondition` | 400    | Something has to happen first, such as signing a computer in or choosing a plan. |
| `resource_exhausted`  | 429    | Slow down and try again later.                                                   |
| `unavailable`         | 503    | The computer is offline. Try again when it is back.                              |

## Streaming

A few methods stream, such as the one that starts a session. Generate a client for them from the [OpenAPI file](pathname:///openapi.yaml), or use any [Connect](https://connectrpc.com/) library.

Everything below is one method per row. The full machine-readable description is at [`/openapi.yaml`](pathname:///openapi.yaml).
