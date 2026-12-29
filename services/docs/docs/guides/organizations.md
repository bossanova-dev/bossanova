---
title: Organizations
description: Work with a team. Invite people, share sessions and notes, connect GitHub, and choose who may do what.
slug: /guides/organizations
---

An organization is a team in Bossanova. Its members share projects, and if you like, sessions, notes and review pages. It needs [Bossanova Cloud](/computers/plans).

You also have a personal one that is only yours. You don't have to do anything with it.

## Create one {#create}

1. Open **Settings** and choose **New organization** at the bottom of the sidebar.
2. Give it a name.
3. Start Cloud when you are asked.

<Screenshot src="org-general" alt="The General page of an organization" />

## Invite people {#invite}

Open **Settings**, your organization, **Members** and choose **Invite**. You can enter several email addresses at once. They get an email with a link and don't need an account yet.

<Screenshot src="members" alt="The members of an organization with their roles" />

| It says                           | Meaning                                |
| --------------------------------- | -------------------------------------- |
| **Invitation sent**               | They haven't accepted yet              |
| **Accepted, waiting for sign-in** | They have to sign in to Bossanova once |

### Confirm each other {#verify}

Sessions are encrypted between people too. So an owner and a new member confirm each other once:

1. The new member opens **Members** and reads their fingerprint to you, on a call or in person.
2. You choose **Verify** next to their name and type it.
3. You read yours to them. They choose **Confirm owner** and type it.

Their computers have to be on for the last step. On a computer without a browser, use the command that the owner gives you:

```bash
boss org roster trust --head <head>
```

## Who may do what {#roles}

|                                         | Owner | Member |
| --------------------------------------- | ----- | ------ |
| See the organization and its members    | Yes   | Yes    |
| Use shared projects, sessions and notes | Yes   | Yes    |
| Add a project                           | Yes   | Yes    |
| Make triggers                           | Yes   | Yes    |
| Invite and remove people, change roles  | Yes   |        |
| Billing and webhooks                    | Yes   |        |
| Sharing and review page settings        | Yes   |        |
| Rename or delete the organization       | Yes   |        |

There is always at least one owner. You can't change your own role.

## Projects {#repositories}

A project belongs to one organization. Its sessions, notes and triggers then belong there too. Without one, they are in your personal organization.

In [the web app](https://app.bossanova.dev), open **Settings**, **Repositories**, choose the project and pick the **Organization**.

## Share sessions {#share}

At first, everybody sees only their own sessions. On the **General** page, an owner can turn on **Share sessions with members**. Then members can see and open each other's sessions in the projects of the organization.

Notes have a switch of their own. See [Notes](/guides/notes).

## Connect GitHub {#github}

With the Bossanova app for GitHub, changes on a pull request show right away instead of within a minute. [Triggers](/guides/inbound-triggers#github) need it.

1. In [the web app](https://app.bossanova.dev), open **Settings**, **Repositories** and choose the project.
2. Next to **GitHub updates**, choose **Make it instant** and pick the repositories it may see.

<Screenshot src="github-updates" alt="The settings of a project. GitHub updates show within a minute, and a button makes them instant" />

If your GitHub organization doesn't let you install apps, GitHub asks an administrator for you.

## Review pages {#review-pages}

An owner decides on the **Review pages** page whether [review pages](/sessions/review-pages) are stored with us, and who can open them: only members, or anyone with the link.

<CommandTabs
chat="are review pages turned on for our organization?"
cli={`boss proof hosting status
boss proof hosting off`}
mcp="get_proof_hosting"
mcpArgs={`{ "organization_id": "<organization-id>" }`}
/>

## Leave, remove, delete {#leave}

- **To remove somebody**, choose them under **Members**. They lose access at once.
- **To leave**, open **General** and choose **Leave**. The last owner has to make somebody else an owner first.
- **To delete the organization**, first remove all members, delete its sessions and cancel Cloud. Then open **General** and choose **Delete…**. This can't be undone.

## With the API {#api}

Everything here can be done with [the API](/reference/api/organizations). Commands that only an owner may use act on your active organization.

## If it says no {#problems}

| Message                                                                            | What helps                                                           |
| ---------------------------------------------------------------------------------- | -------------------------------------------------------------------- |
| `that person is already a member of this organization or has a pending invitation` | Revoke the old invitation, then send a new one                       |
| `organization invite rate limit exceeded`                                          | Wait a few minutes. You can send ten at once, then five a minute     |
| `an organization must keep at least one owner`                                     | Make somebody else an owner first                                    |
| `a personal organization cannot be left`                                           | It belongs to your account. The same goes for deleting it            |
| `this organization still has members`, `… sessions`, `… a cloud subscription`      | Remove those first, then delete it                                   |
| `organization owner role required`                                                 | Ask an owner                                                         |
| `organization membership required`                                                 | You aren't a member, or another organization is active. Switch first |
| `the organization directory is temporarily unavailable`                            | Try again later                                                      |
