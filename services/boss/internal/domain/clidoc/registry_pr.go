package clidoc

func prProse() map[string]Prose {
	return map[string]Prose{
		"boss pr sign-offs": {
			Long: "Lists every non-archived session whose attention kind is REVIEW " +
				"(verify parks waiting for your sign-off), oldest park first. " +
				"Each row shows the PR number, title, park label or asks, how long " +
				"it has waited, and the `boss pr approve <n>` command to approve it. " +
				"An empty list prints \"No PRs wait for your sign-off.\" and exits 0. " +
				"`--json` emits `{\"sign_offs\": […]}` — always an array, never `null`.",
			Examples: []Example{
				{Command: "boss pr sign-offs"},
				{Command: "boss pr sign-offs --repo acme/app"},
				{Command: "boss pr sign-offs --json"},
			},
		},
	}
}
