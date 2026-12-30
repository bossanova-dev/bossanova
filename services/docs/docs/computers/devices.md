---
title: Your devices
description: How a new phone, browser or computer gets to your encrypted sessions, how to decide that yourself, and how to get back in with your recovery phrase.
---

Your sessions are encrypted, and only your own devices have the key. A new device gets it from one of your computers.

## Sign in on a new device {#sign-in}

Sign in, and wait a few seconds. One of your computers adds the new device to your list, and your sessions open. That computer has to be on, with Bossanova running. If none is, [approve the device](#approve) from another one.

You get an email and a notification each time. If you don't know the device, [remove it](#remove) at once, then change the password of the account you sign in with.

### Decide about each device yourself {#ask-first}

This way, whoever gets into your account, or into your email, can also read your sessions. So could our own servers, if somebody took them over. If you don't want that, open **Settings**, **Devices** at [app.bossanova.dev](https://app.bossanova.dev) and turn off **Let new devices in when I sign in**. In the Mac and iPhone apps, the switch is under **Settings**, **Security & access**. From then on, signing in isn't enough. A new device waits until you approve it on one you already use.

Only a device on your list can change this. Your computers check that for themselves, so we can't turn it back on.

## Approve a new device {#approve}

You need this if you turned off letting new devices in, or if none of your computers is on.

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

## How many devices {#how-many}

Without Cloud, one computer and one phone or browser. All devices on your list keep their key, so [switching](/computers/plans#second-device) needs no new approval.

## Your computers {#confirm}

A device you have approved trusts every computer on your list. You don't have to confirm them one by one.

Bossanova only stops you if a computer's fingerprint, a row of letters and digits, is no longer the one this device confirmed before. Terminals and files on that computer then stay closed. That is normal after you have set up the computer again. If you haven't, find out why first.

To open it again, go to **Settings**, **Devices** (on the Mac, **Security & access**). Compare the fingerprint with the one that the computer shows under **Settings**, **Security & access**, or with:

```bash
boss devices fingerprint
```

If they are the same, choose **Forget old** or **Forget old key**. The Mac and iPhone apps then ask you to confirm the new one.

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

Browsers can delete what a site has saved, for example when you clear your history. The browser then counts as a new device. Remove the old entry when it is offered.
