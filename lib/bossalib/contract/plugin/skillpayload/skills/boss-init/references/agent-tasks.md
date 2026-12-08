# Agent tasks: prove, then offer

Some checks have a fix that only an agent can do, such as writing a script or a workflow file.
The check's `fix.agent_task` text says what is needed. If this skill ships a task reference for that
check id under `references/tasks/`, read it too. It adds the task-specific steps and proof.

Nothing reaches the setup pull request until it is proven and the person accepts it.

## Draft

1. List every path you intend to write before you write anything. Run
   `git status --porcelain -- <paths>`. If any path already has uncommitted changes, it is the
   person's work. Ask before touching it, and do not draft over it without a yes.
2. Write the draft into the registered checkout's working tree, the same checkout
   `boss init apply` writes to. Write only the listed paths. Keep a record of which ones are new
   files and which ones already existed, and first copy each existing one to a scratch directory
   outside the checkout. That copy is its pre-draft state, which may hold changes accepted earlier
   in this run and not yet committed.
3. Do not stage or commit anything, and do not switch branches.
4. If the check reads a value the daemon stores rather than a file, such as a repository's setup or
   serve script, the proof stores the draft with `boss repo update`. Note the current value from
   `boss repo show <id>` before that.

## Prove

Run the smallest command that shows the draft works, for example the script itself or the tool
that reads the file. Then run `boss init check --json` again. The check must no longer need action.
A draft is proven only when both pass. Keep the output to show the person.

If the proof fails, fix the draft and prove it again. Stop after a few attempts. An unproven draft
is never offered as done.

## Offer

Show the person the files, a short diff and the proof output. Offer:

- **accept**: keep the files in the checkout. Add every path you wrote, except
  `.boss-project.json` and `.boss-skills.json`, to this run's `--include` list for
  `boss init --setup-pr`. Those two config files are carried automatically.
- **change**: take the person's change, prove the draft again, and offer it again.
- **decline**: discard the draft, then offer to record a decline for the check with its reason.

## Discard

Discard exactly the files the draft wrote, and nothing else. Put each path that already existed back
from its pre-draft copy, never with `git restore`, which resets it to the last commit and drops
changes accepted earlier in this run. Delete new files with `git clean -f -- <path>`, never without
explicit paths. Then confirm that each restored file is byte-identical to its copy and that
`git status --porcelain -- <paths>` matches what it showed before the draft. Put any daemon value the
proof changed back to its noted value with `boss repo update` (an empty string clears it), and
confirm `boss repo show <id>` shows it. Discard any draft that was not proven or not accepted
before you move on.
