---
title: Use Bossanova on Windows
description: Run agents on Windows through WSL 2, or steer another computer from the web app.
---

There is no Windows version of Bossanova yet. You have two ways to use it.

## Steer another computer {#browser}

If your agents run on a Mac or a Linux machine, you need nothing on Windows but a browser. Open [app.bossanova.dev](https://app.bossanova.dev) and sign in. [The web app](/install/browser) has the steps.

## Run agents on Windows with WSL 2 {#wsl}

WSL 2 is a Linux system inside Windows, and Bossanova runs there on an Intel or AMD processor. We don't test this setup for each release.

1. Install WSL. In PowerShell:

   ```powershell
   wsl --install
   ```

2. Turn on systemd, which keeps the background service running. In the Linux terminal, put this in `/etc/wsl.conf`:

   ```ini
   [boot]
   systemd=true
   ```

3. Restart WSL. In PowerShell:

   ```powershell
   wsl --shutdown
   ```

4. Open the Linux terminal again and follow [Install on Linux](/install/linux).

Keep your projects inside Linux, such as in `~/code`. Under `/mnt/c` git is slow, and file permissions get in the way of setup scripts.

Windows stops WSL a little while after its last terminal closes, and your agents stop with it. Leave a terminal open while they work.
