package session

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/api/cli/cliutil"
)

// poolFlags reads --pool and --subagent-pool, refusing the combinations the
// daemon would otherwise have to guess at: both choose accounts, so --pool
// excludes --account, and neither has a picker on the interactive path.
func poolFlags(cmd *cobra.Command, nonInteractive bool) (pool, subagentPool *string, err error) {
	if cmd.Flags().Changed("pool") {
		v, _ := cmd.Flags().GetString("pool")
		if v == "" {
			return nil, nil, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("--pool needs a pool name (or anthropic)"))
		}
		pool = &v
		if cmd.Flags().Changed("account") {
			return nil, nil, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf(
				"--pool and --account both choose the main agent's account; set one"))
		}
	}
	if cmd.Flags().Changed("subagent-pool") {
		v, _ := cmd.Flags().GetString("subagent-pool")
		subagentPool = &v
	}
	if (pool != nil || subagentPool != nil) && !nonInteractive {
		return nil, nil, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf(
			"--pool and --subagent-pool are supported only on the non-interactive --repo + --prompt path"))
	}
	return pool, subagentPool, nil
}

// validatePRFlag rejects a --pr the request cannot honour: a non-positive
// number, a pairing with --quick-chat or --defer-pr, or the interactive path,
// which has no PR picker to carry it.
func validatePRFlag(pr *int32, quickChat, deferPR, nonInteractive bool) error {
	if pr == nil {
		return nil
	}
	switch {
	case *pr <= 0:
		return cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("--pr must be a positive pull request number, got %d", *pr))
	case quickChat:
		return cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf(
			"--pr and --quick-chat are mutually exclusive: a quick chat has no branch to check the PR out on"))
	case deferPR:
		return cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf(
			"--pr and --defer-pr are mutually exclusive: --pr names a PR that already exists"))
	case !nonInteractive:
		return cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf(
			"--pr is supported only on the non-interactive --repo + --prompt path"))
	}
	return nil
}
