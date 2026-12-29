package clidoc

// splitDoc documents `boss session split`.
var splitDoc = Prose{
	Long: "End a session's pull request where it is and go on in the next one, for work that is " +
		"easier to review in parts. The pull request is named with --finished and put up for " +
		"review, and a session of its own looks after it. This session, with its chat and " +
		"worktree, moves to a new branch with a draft pull request stacked on it. Uncommitted " +
		"files come along. Commit and push the finished part first. An agent stops at four parts " +
		"by itself; --asked-for goes on when a person wants more. Local daemon only.",
	Examples: []Example{
		{Command: `boss session split --finished "Add a rounding helper"`},
		{Command: `boss session split abc123 --finished "Use it at checkout" --asked-for`},
	},
}

// foldDoc documents `boss session fold`.
var foldDoc = Prose{
	Long: "Make one pull request again of the parts a session split its work into. Its commits go " +
		"onto the lowest part that is still open, and the sessions of the parts in between are " +
		"archived. Commit and push first. Local daemon only.",
	Examples: []Example{{Command: "boss session fold abc123"}},
}
