---
title: Pools and other models
description: Run Claude Code on GLM, Kimi, DeepSeek or OpenRouter models, or send only its subagents there, to save your Claude limits for the hard parts.
---

Claude Code can work with models from other companies. You bring an API key, and Bossanova takes care of the rest. Keys for the same company and model form a **pool**, and when one key runs out, the next one in the pool takes over.

You can use a pool for a whole session, or only for subagents. The second is popular: Claude does the thinking, and a cheaper model does the legwork.

## Add a key {#add}

<CommandTabs
app="**Settings**, **Agent accounts**, **Add account**, **Third-party model**. Pick the company and the model, and paste the key."
cli={`boss account add claude --label zai-1 --preset zai --token-stdin < key.txt`}
/>

Bossanova asks the company whether it accepts the key before it saves it.

| Company    | `--preset`   | Models. The first is the standard one                                                                              |
| ---------- | ------------ | ------------------------------------------------------------------------------------------------------------------ |
| Z.ai       | `zai`        | `glm-5.4`                                                                                                          |
| Kimi       | `kimi`       | `kimi-k3`, `kimi-k3.1-pro`                                                                                         |
| DeepSeek   | `deepseek`   | `deepseek-flash`, `deepseek-v4-pro`                                                                                |
| OpenRouter | `openrouter` | `z-ai/glm-5.4`, `moonshotai/kimi-k3.1-pro`, `deepseek/deepseek-v4.1-flash`, `minimax/minimax-m4`, `qwen/qwen4-max` |
| Any other  | `custom`     | Give `--upstream`, `--base-url` and `--model`                                                                      |

Choose a model with `--model`. It doesn't have to be in the list. The company has to offer an address that works like Anthropic's API.

The pool is named after the company, with the model if there are several, such as `zai` or `kimi-k3`. Add more keys with that name:

```bash
boss account add claude --label zai-2 --upstream zai --token-stdin < key2.txt
```

If you already have a pool and want a second one from another company, add `--new-pool`. Without it, Bossanova takes a name it doesn't know for a typing mistake.

`boss account ls` lists your pools and how many of their keys are ready.

## Use it for a session {#session}

<CommandTabs
app="Pick the pool on the new session card."
cli={`boss new --repo storefront --pool zai --prompt "…"`}
mcp="create_session"
mcpArgs={`{
  "repo_id": "<repo-id>",
  "pool": "zai",
  "prompt": "…"
}`}
/>

If all keys of the pool are used up, the session stops with an error. It never moves to your Claude account, and a Claude session never moves to a pool.

## Use it for subagents only {#subagents}

<CommandTabs
app="Pick it under **Subagents** on the new session card."
cli={`boss new --repo storefront --subagent-pool zai --prompt "…"`}
mcp="create_session"
mcpArgs={`{
  "repo_id": "<repo-id>",
  "subagent_pool": "zai",
  "prompt": "…"
}`}
/>

Only subagents that don't ask for a certain model go to the pool. Claude Code's own Explore and Plan agents stay on Claude.

To change it in a running chat, use `boss account switch <session-id> --subagent-pool zai`. The chat restarts and continues. `same` brings the subagents back to the main model.

### For a whole project {#default}

<CommandTabs
app="**Settings**, **Repositories**, your project, **Default subagent pool**."
chat="send subagents to the zai pool for storefront"
cli="boss repo update <repo-id> --subagent-pool zai"
mcp="update_repo"
mcpArgs={`{
  "id": "<repo-id>",
  "default_subagent_pool": "zai"
}`}
/>

A session can still choose something else. If the pool has no key left, new sessions start without it.

## Claude inside Codex, Antigravity and Grok {#child}

These agents sometimes start Claude for a part of the work, with `claude -p`. With `--subagent-pool` on their session, that part runs on the pool.

## What to expect {#limits}

- Claude Code uses some features that only Anthropic has. A company that doesn't know them may answer with an error. Try a short session first.
- Your code goes to the company whose model you use. [What is sent where](/reference/privacy#third-party-upstreams).
- Usage shows for Z.ai's coding plans. For other companies you see a dash.
- Keys stay in your computer's keychain. They are never in the session's environment.
