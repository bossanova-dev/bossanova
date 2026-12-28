---
title: Accounts on several computers
description: Sign in to an agent once and use the account on all your computers, encrypted from one to the next.
---

If you use Bossanova on more than one computer, you don't have to sign in to every agent on each. A **synced** account works on all of them, or on the ones you choose.

## Choose where an account works {#where}

Open **Settings**, **Agent accounts**. The list has two parts: **Synced**, and one for each computer with the accounts that are only there.

Open an account and choose:

- **All computers**, including ones you add later
- **Selected computers**

The computers share what they know. If one of them reaches the account's limit, the others stop using it until it starts again. A new sign-in reaches all of them.

## The same account twice {#link}

If you signed in to the same account on two computers, Bossanova asks whether they are one. Choose **Link** to make them one synced account, or **Keep separate**.

## How the sign-in travels {#private}

Your computer encrypts the sign-in for each of your other computers. Bossanova Cloud passes it on and can't read it. For that, all of your computers need to be [approved devices](/computers/devices).

A key for a [third-party model](/agents/pools) is synced only once all your computers are online and have a version of Bossanova that knows such keys. Until then it stays where you added it, and the list says which computer it is waiting for.

## Remove it here or everywhere {#remove}

<CommandTabs
app="**Settings**, **Agent accounts**, the account's **⋯** menu, **Remove**."
cli={`boss account remove <account> --this-machine
boss account remove <account> --everywhere`}
mcp="remove_account"
/>
