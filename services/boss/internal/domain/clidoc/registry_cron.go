package clidoc

// bossCronAddLong and bossCronChatExample are the prose for `boss cron add`,
// kept beside the main registry so registry.go stays inside its file-size budget.
const bossCronAddLong = "Create a recurring job. Every fire starts a new session running " +
	"`--prompt` against `--repo`, so write the prompt as a complete " +
	"standing instruction: it is read by a fresh agent that cannot see what " +
	"any previous fire did. Pass `--zero-output` for a job that changes " +
	"nothing in the repository (a sweep or a report), so no worktree, branch " +
	"or PR is created for it. A `--gate` command runs before each fire and " +
	"skips it when it exits non-zero — use one to avoid waking an agent that " +
	"would find no work to do. `--concurrency` decides what a fire does while " +
	"the job's previous run is still working: `skip` (the default) skips the " +
	"fire, `cancel-in-progress` stops the previous run and starts a new one, " +
	"and `allow-concurrent` starts a new run alongside it — the right choice " +
	"for a job whose runs each claim their own work, like boss-build. Cap " +
	"those runs with `--max-concurrent-runs`: a fire is skipped while that " +
	"many are working, and a run whose PR is in review does not count. " +
	"`--respect-system-load` makes a scheduled fire wait while the computer " +
	"is short of processor or memory, checking every minute until the next " +
	"fire is due. The limits come from its cores and memory.\n\n" +
	"Pass `--chat <chat-id>` to wake an existing chat instead. The chat must " +
	"be a coordinator or operator chat in a session on this daemon that is " +
	"not archived. A fire then creates no session: the prompt arrives in that " +
	"chat as a new turn, and the worktree, branch and PR settings are ignored. " +
	"While the chat is working, `skip` skips the fire and `allow-concurrent` " +
	"queues the turn behind the current one; `cancel-in-progress` is refused. " +
	"Archiving or deleting the chat's session disables the job.\n\n" +
	"Do not use this to wait for or monitor something already in flight; see " +
	"`boss cron` above for why, and for the commands that do that job."

var bossCronChatExample = Example{
	Command: `boss cron add --name "morning" --schedule "0 8 * * 1-5" ` +
		`--chat <chat-id> --prompt "Check the open work and report what needs a decision."`,
	Explanation: `wake an existing orchestrator chat every weekday morning; no new session`,
}
