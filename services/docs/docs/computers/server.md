---
title: Run it on a server
description: Set up Bossanova on a Linux server or a Mac without a screen, so agents work around the clock.
---

A computer that is always on is the best place for scheduled jobs and long work. A small Linux server or a Mac mini is enough.

## Linux {#linux}

1. Install `git`, `tmux`, the GitHub CLI and an agent, as described under [Install on Linux](/install/linux).
2. Install Bossanova and its service:

   ```bash
   brew install bossanova-dev/tap/bossanova
   boss daemon install
   ```

3. Let the service run when you aren't logged in:

   ```bash
   sudo loginctl enable-linger "$USER"
   ```

4. Sign in. All three show a link that you can open on another device:

   ```bash
   gh auth login
   claude setup-token
   boss login
   ```

5. Approve the server on a device you already use.
6. Check it:

   ```bash
   boss daemon doctor
   ```

Now add a project. This only works on the server itself:

```bash
boss repo add
```

Use an ordinary user, not `root`. Agents can do anything that this user can.

### Where secrets are kept {#keyring}

A server usually has no keyring. Bossanova then keeps secrets in an encrypted file. Its key is in `~/.config/bossanova/keyring.key`, which only your user can read, so keep your home folder private.

If there is a keyring but nobody who can type its password, choose the file yourself:

```bash
systemctl --user edit bossd
```

```ini
[Service]
Environment=BOSS_KEYRING_BACKEND=file
```

Then run `boss daemon restart`.

## A Mac without a screen {#mac}

- **Keep projects out of** Documents, Desktop and Downloads. macOS asks for permission there, and nobody would see the question. A folder such as `~/code` is fine.
- **Let it log in by itself** under **System Settings**, **Users & Groups**, because the service starts when you log in.
- **Stop it from sleeping** under **System Settings**, **Energy**.
- **Update it at the screen**, or over Screen Sharing, if macOS might ask for something.

### Several people on one Mac {#unattended}

When someone else is in front, macOS doesn't start services for you. Agents that run carry on, but after a crash or a restart they stay off. To start the service even for a user who isn't in front, add this to [the settings file](/reference/settings) of that user:

```json
{ "daemon_supervision_mode": "unattended" }
```

Then install the service again, this time with administrator rights:

```bash
sudo boss daemon install
```

Every user needs their own projects, agents and settings.

## Containers {#containers}

Without systemd, start the service yourself as the main program of the container:

```bash
bossd
```

Keep `~/.config/bossanova`, `~/.bossanova` and your projects on a volume, or they are gone with the container. Agents and `gh` have to be installed and signed in inside.

## Update it {#update}

```bash
boss upgrade
```

Open chats carry on. A scheduled run that is in the middle of something is stopped, so pick a quiet moment. [Update Bossanova](/upgrade) says more.

## Look after it from afar {#manage}

In the apps, choose the server under **Settings**, **Computers**. Or use [SSH](/guides/remote-daemons#ssh):

```bash
boss --host build-box
```
