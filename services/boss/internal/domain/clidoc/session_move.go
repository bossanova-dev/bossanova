package clidoc

// moveDoc documents `boss session move`.
var moveDoc = Prose{
	Long: "Move a session to another of your computers, for example before this one sleeps. Its " +
		"chats, its commits and its uncommitted files go along, end-to-end encrypted. Its agents " +
		"stop here and go on there, in the same conversations. A quick chat works in the " +
		"repository's own folder, so it moves without files: what it changed and did not push " +
		"stays behind. Files git ignores " +
		"go along only when nothing else has them; what a tool makes again is made again there. " +
		"Both computers have to be online and signed in to the same account. A session that " +
		"can't move stays as it is, and the command says why. Only Claude Code and Codex " +
		"conversations can move. Local daemon only.",
	Examples: []Example{
		{Command: "boss session move abc123 --to build-box"},
		{Command: "boss session move abc123 --to build-box --check"},
	},
}
