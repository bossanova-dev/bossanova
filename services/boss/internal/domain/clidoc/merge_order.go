package clidoc

// mergeOrderDoc documents `boss repo merge-order`.
var mergeOrderDoc = Prose{
	Long: "Show the order in which a repository's pull requests that are ready to merge need the " +
		"fewest rebases. bossd tries the merges in memory, so nothing is changed. Pull requests that " +
		"conflict with nothing come first, then each stack, then the ones that change the same code. " +
		"--run merges them all in that order in the background. One that cannot merge is skipped with " +
		"whatever is stacked on it, and the rest go on; run the command again to follow it, and " +
		"--stop ends it after the merge it is making. Local daemon only.",
	Examples: []Example{
		{Command: "boss repo merge-order abc123"},
		{Command: "boss repo merge-order abc123 --run"},
	},
}
