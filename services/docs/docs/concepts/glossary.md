---
title: Words we use
description: Short definitions of the words Bossanova uses, from session and worktree to confidence and roster.
---

| Word                              | What it means                                                                                             |
| --------------------------------- | --------------------------------------------------------------------------------------------------------- |
| **Session**                       | One task, with its own copy of the project, its own branch and one or more chats.                         |
| **Chat**                          | One agent at work inside a session.                                                                       |
| **Agent**                         | A coding assistant that runs on your computer, such as Claude Code or Codex.                              |
| **Repository**, or project        | A folder that git keeps history for. The apps also call it a project.                                     |
| **Worktree**                      | A second copy of a project that shares its git history. Each session has one. [More](/concepts/worktrees) |
| **Branch**                        | A line of changes in git. Each session works on its own.                                                  |
| **Pull request** (PR)             | A proposal on GitHub to add a branch's changes to the main one.                                           |
| **Checks**, or CI                 | Tests and other jobs GitHub runs on a pull request.                                                       |
| **Background service**, or daemon | `bossd`, the program on your computer that runs the agents.                                               |
| **Computer**, or machine          | Somewhere Bossanova is installed and agents run.                                                          |
| **Device**                        | Anything you approved to read and steer your sessions: a computer, a phone or a browser.                  |
| **Needs you**                     | The list of sessions waiting for a person.                                                                |
| **Catch up**                      | Going through that list one card at a time.                                                               |
| **Human task**                    | A question an agent leaves for a person and waits on.                                                     |
| **Review page**, or proof page    | A page an agent makes to show what it changed and why it should work.                                     |
| **Confidence**                    | How sure the automatic review is about a pull request: high, moderate, low or blocked.                    |
| **Parked**                        | Set aside for a person, because the automatic review was not sure enough to merge.                        |
| **Verify**                        | The automatic review that judges a pull request before it merges.                                         |
| **Repair**                        | An agent run that fixes failing checks, conflicts or review comments.                                     |
| **Skill**                         | Instructions an agent loads for a certain kind of job.                                                    |
| **Schedule**, or cron job         | A session that starts at set times.                                                                       |
| **Trigger**                       | A session that starts when something happens, such as a new issue.                                        |
| **Account**                       | A sign-in for an agent, such as a Claude plan. You can add several.                                       |
| **Rotation**                      | Moving a chat to another account when one runs out of usage.                                              |
| **Pool**                          | A set of accounts at one provider that sessions share.                                                    |
| **Quick chat**                    | A session without its own copy or branch, for a question about the project.                               |
| **Snooze**, or Not now            | Hiding a session until later, or until it changes.                                                        |
| **MCP**                           | Model Context Protocol, a standard way to give an agent tools.                                            |
| **ACP**                           | Agent Client Protocol, a standard way to run an agent from an app.                                        |
