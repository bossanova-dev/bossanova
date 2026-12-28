---
title: Add other agents
description: Use Goose, Gemini CLI, Qwen Code, Mistral Vibe and any other agent that speaks the Agent Client Protocol.
---

Many agents speak a common language, the [Agent Client Protocol](https://agentclientprotocol.com). Bossanova can run any of them.

<CommandTabs
app="**Settings**, **Computers**, your computer, **Add agent…**. Pick one from the list."
cli={`boss plugin acp available
boss plugin acp add goose`}
/>

<Screenshot src="add-agent" alt="The Add agent list, with Goose, Gemini CLI, Qwen Code and others, and a link to add one by its command." />

Bossanova downloads it and checks that the download is the right one. It is ready right away, with nothing to restart. You choose it like any other agent: for a session, for a schedule or as your default.

These agents only run in [projects you trust](/repositories/add#trust), because some of them load settings from the project.

## Sign in {#sign-in}

An agent that needs an account asks for it in its first chat, with a link or a code. Open the link on any device and paste what it gives you into the answer. If your browser ends on a page that doesn't load, paste that page's address. What you paste isn't kept in the chat.

If it needs an API key, enter the key in the same **Agents** section. In a terminal, set the variable first and name it:

```bash
export GEMINI_API_KEY=…
boss plugin acp add gemini --env GEMINI_API_KEY
```

The key stays on that computer, in a file only you can read.

## One that isn't in the list {#command}

Choose **Add one by its command…**, or:

```bash
boss plugin acp add --name my-agent -- my-agent acp
```

What follows `--` is the command that starts your agent.

## What is different {#limits}

- An old chat can be continued only if the agent can load old sessions.
- You can choose a model or an effort only if the agent offers them.
- Switching accounts and Bossanova's skills are for Claude Code, Codex, Antigravity and Grok.

## Update or remove {#remove}

Add an agent again to update it. `boss plugin acp list` shows what you have, and `boss plugin acp remove goose` removes one. Its open chats end and its keys are deleted. The chats' history stays.
