---
title: Talk to an agent
description: Read a chat, answer questions, send files, use the terminal, stop an agent, and see what happens to messages it can't take yet.
---

Open a session and choose **Chats**. Your messages are on the right and the agent's are on the left. What it did in between is folded into one line. Click the line to see each step.

<Screenshot src="chat" alt="A chat with an agent. Its steps are folded into one line, and its question is above the reply box with the answers as buttons." />

## Answer a question {#questions}

A question sits above the reply box with the agent's own suggestions. Click one, or type your own answer.

If the agent asks to run a command, you see the whole command first, with the answers the agent offers.

<CommandTabs
app="Click an answer, or type one."
chat="tell the storefront session to use Stripe"
cli={`boss chat send <chat-id> "Use Stripe"`}
mcp="send_chat_message"
/>

## Send files {#files}

Drop files on the reply box, paste a screenshot or use the paperclip. The agent gets each file before your message. This also works when the agent is on another computer.

## Messages that wait {#waiting}

You can write at any time. If the agent can't take your message yet, because it has a question open or its computer is offline, the message waits in the chat with a note that says so. It goes by itself. Until then you can edit it or take it back.

## Use the agent's own screen {#terminal}

The **Terminal** tab shows what the agent's program shows, and you can type in it. Use it for things only the agent's program has, like its own `/` commands. In the terminal app, this is what you see when you open a chat, and **Ctrl X** takes you back.

## Several chats in one session {#new-chat}

**New chat** starts a second agent on the same branch, in the same folder. Use it for a fresh look, a second opinion from another agent, or a question that shouldn't distract the first.

<CommandTabs
app="Press **N** in the session, or click **+** beside the chats."
chat="ask codex to review what this session did, in a new chat"
cli={`boss chat new <session-id> --agent codex --json
boss chat send <chat-id> "Review the changes on this branch"`}
mcp="start_chat"
/>

Two agents in one folder can overwrite each other's work. Let one write and the other read, or [start a second session](/sessions/start).

## Stop an agent {#stop}

Choose **Stop agent…** in the **⋯** menu. The chat stays, and your next message starts the agent again where it was.

## Delete a chat {#delete}

Choose **Delete chat** in the chat's menu. It goes to the session's chat trash, where you can bring it back until the session is deleted.

## Coming back later {#resume}

You can close every app. The agent works on, and the chat is as you left it when you return. If the computer restarts, its chats say **stopped**. Write to one, and its agent starts again where the conversation ended.
