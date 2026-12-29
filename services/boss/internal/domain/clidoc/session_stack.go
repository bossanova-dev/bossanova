package clidoc

// stackOnDoc documents `boss session stack-on`.
var stackOnDoc = Prose{
	Long: "Move a session's branch and pull request onto another open pull request, for work that " +
		"needs code only that one has. The session's own commits are replayed there, so its pull " +
		"request shows just its own change. bossd then keeps it in place: it follows the one below " +
		"when that has changed and passed, and moves to the default branch when that merges. Pass " +
		"default to take it off again. Commit and push first. Local daemon only.",
	Examples: []Example{
		{Command: "boss session stack-on abc123 5512"},
		{Command: "boss session stack-on abc123 default"},
	},
}
