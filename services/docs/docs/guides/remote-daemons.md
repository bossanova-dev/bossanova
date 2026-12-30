---
title: Several computers
description: See the sessions of all your computers in one place, start work on any of them, or reach one over SSH without an account.
slug: /guides/remote-daemons
---

Agents can run on a fast desktop, a Mac mini in the corner or a server, while you sit somewhere else. There are two ways to reach them.

|          | With an account             | [Over SSH](#ssh)            |
| -------- | --------------------------- | --------------------------- |
| You see  | All computers in one list   | One computer at a time      |
| Works in | All apps                    | The terminal app and `boss` |
| Needs    | Signing in on each computer | SSH access                  |

## With an account {#account}

1. [Install Bossanova](/install) on the other computer.
2. Run `boss login` there, or sign in to its Mac app.
3. [Approve it](/computers/devices) when you are asked.

With [Cloud](/computers/plans), its sessions then appear in your list. The free plan shows one computer at a time, and you can [switch](/computers/plans#second-computer).

<Screenshot src="computers" alt="The list of computers with their state and version" />

When you start a session, choose the computer next to the project. A project has to be [added](/repositories/add) on each computer where you want to use it.

If a computer is off, its sessions aren't in the list, and a line at the top tells you which one is missing.

### Change its settings from here {#settings}

Under **Settings**, **Computers**, choose a computer. You can restart it, update it and change its default agent, without going there. To sign in its agents, use **Settings**, **Agent accounts**. Projects are added on the computer itself, with `boss repo add`.

<Screenshot src="machine-settings" alt="The settings of one computer" />

### Remove it {#remove}

In the web app, open **Settings**, **Computers**, choose the computer and click **Remove…**. The Mac app and the iPhone app only offer this for a computer that is offline. Its sessions stay on it. In a terminal, run `boss daemon remove <name>`.

## Over SSH {#ssh}

This needs no account, and nothing goes through our server.

```bash
boss --host workstation
```

You get the terminal app as if you sat there. It works with every command:

```bash
boss --host deploy@build-box repo ls
```

`workstation` is anything you can give to `ssh`, including a name from `~/.ssh/config`. Ports, keys and jump hosts are taken from there.

The other computer has to run Bossanova already, under the same user you sign in with.

### If it can't find Bossanova there {#host-socket}

Try the two parts one by one:

```bash
ssh workstation true
ssh workstation boss env --json
```

If the first one fails, SSH isn't set up. If the second one says that `boss` isn't found, your shell there sets the `PATH` only when you log in yourself. Give the address of the service instead:

```bash
boss --host workstation --host-socket /home/sam/.config/bossanova/bossd.sock
```

You find it by running `boss env --json` on that computer, under `daemon.socket`.

### Paste a screenshot {#paste}

It works with `boss --host`: Bossanova copies the picture to the other computer. It can't work if you first go there with `ssh` and start `boss` then, because the picture stays on your side.

### Good to know {#ssh-notes}

- If the connection drops, Bossanova connects again by itself. The agents don't notice.
- Inside your own tmux, press the tmux key twice to reach the one on the other side.
- If colors look wrong, the other computer doesn't know your terminal. Run `infocmp -x $TERM | ssh workstation tic -x -` once.
- `boss daemon …` always means the computer you sit at. Use `ssh workstation boss daemon restart`.
- To add a Claude account there, create a token with `claude setup-token` and give it to `boss --host workstation account add claude --token-stdin`.

## On a server {#server}

See [Run it on a server](/computers/server).
