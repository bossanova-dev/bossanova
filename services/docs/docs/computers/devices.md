---
title: Approve your devices
description: Why every new phone, browser and computer has to be approved once, how to do it, and how to get back in with your recovery phrase.
---

Your sessions are encrypted so that we can't read them. Only your own devices have the key. That is why a new one has to be approved by one you already use.

## Approve a new device {#approve}

1. Sign in on the new device. It shows a code with six digits.
2. On a device you already use, Bossanova asks about it. Compare the two codes.
3. If they are the same, approve it.

You have ten minutes. After that, ask again on the new device.

<Screenshot src="device-join" alt="The Mac app asks whether to approve a new browser and shows a six-digit code" />

You can also scan the code on the screen with an iPhone that is already approved.

### If nobody asks you {#pending}

Make sure that Bossanova is open on the old device, then look under **Settings**, **Devices**. In the Mac app, this is **Settings**, **Security & access**. On a computer without the app:

```bash
boss devices pending
boss devices approve <request>
```

A new computer asks by itself once you have signed in on it.

## Set up a recovery phrase {#recovery}

The phrase is a list of words. If all your devices are gone, it is the only way back to your old sessions. We don't have a copy and can't make one.

In the app, choose **Set up** when it offers the phrase, or look under **Settings**, **Security & access**. In a terminal:

```bash
boss devices recovery setup
```

Write it on paper or save it in your password manager. A new phrase replaces the old one. To check that you have the right one, run `boss devices recovery verify`.

### Use it {#recover}

1. On a new computer, install Bossanova and run `boss login`.
2. Then run:

   ```bash
   boss devices recover
   ```

3. Type the phrase. This computer can then approve your other devices.

### Without a phrase {#reset}

If no device and no phrase is left, you can start again at [app.bossanova.dev/devices/reset](https://app.bossanova.dev/devices/reset). You keep your account, but what was encrypted before can't be read any more. What is still on your computers isn't lost.

Computers that you still have then ask whether they should trust the new device. Compare its fingerprint and run:

```bash
boss devices trust-reset --fingerprint <fingerprint>
```

## Trust a computer {#confirm}

Before a browser shows the terminal of a computer, it wants to be sure that it is really yours. Under **Settings**, **Devices** (on the Mac, **Security & access**), choose **Confirm…** next to the computer.

You see its fingerprint, a row of letters and digits. Look up the same one on the computer itself, under **Settings**, **Security & access**, or with:

```bash
boss devices fingerprint
```

Choose **It matches** only if they are the same.

If the fingerprint changes later, you get a warning. That is normal after you have set up the computer again. If you haven't, find out why first. Then choose **Forget old** or **Forget old key** and confirm the new one.

## Remove a device {#remove}

Do this at once when you lose a phone or give a computer away. Open **Settings**, **Devices** (on the Mac, **Security & access**) and remove it, or:

```bash
boss devices list
boss devices revoke <device>
```

<Screenshot src="viewer-devices" alt="The list of devices, each with a name, a fingerprint and when it was last used" />

## In an organization {#organization}

If your organization shares sessions, an owner has to confirm you once. You read your fingerprint to each other, best on a call. See [Organizations](/guides/organizations#verify).

## If it doesn't work {#problems}

| Message                                                   | What helps                                                                                      |
| --------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| **Encryption keys are arriving**                          | Wait a few seconds. One of your computers has to be on                                          |
| **Couldn't load your device list**                        | You are offline, or we are. Try again                                                           |
| **Your device list didn't verify**                        | Try again. If it stays, look at the list on a device that works, and remove what you don't know |
| **This browser couldn't create or read its keys**         | Turn off private browsing, and allow the site to save data                                      |
| **This browser doesn't support the keys Bossanova needs** | Update the browser                                                                              |
| **Couldn't send the approval request**                    | Try again                                                                                       |

Browsers can delete what a site has saved, for example when you clear your history. Then approve the browser again, and remove the old entry when it is offered.
