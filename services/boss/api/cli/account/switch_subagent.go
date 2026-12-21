package account

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// keepMainAccount is the `<account>` value that leaves the chat's main account
// alone. It is an alias: with --subagent-pool the account can be left out.
const keepMainAccount = "keep"

// subagentPoolUsage is the --subagent-pool flag's help text.
const subagentPoolUsage = "Move the chat's no-model subagents to this pool (a pool name, \"anthropic\", or \"same\" for the main agent's own pool). " +
	"Changes only the subagent pool, so no <account> is given; the chat restarts to apply it"

// subagentPoolRequest fills req for `boss account switch ... --subagent-pool`.
// It reports whether the flag was given. The flag changes only the subagent
// pool, so the <account> must be left out (or say "keep", the older spelling):
// reading an account as a target would either be ignored or move the main agent
// too, and a daemon that predates the flag would take the request for a switch
// to the system default. Without the flag an account is required.
func subagentPoolRequest(cmd *cobra.Command, req *pb.SwitchSessionAgentAccountRequest, accountArg string, hasAccount bool) (bool, error) {
	isKeep := hasAccount && strings.EqualFold(strings.TrimSpace(accountArg), keepMainAccount)
	if !cmd.Flags().Changed("subagent-pool") {
		switch {
		case !hasAccount:
			return false, fmt.Errorf("an <account> is required unless --subagent-pool is given")
		case isKeep:
			return false, fmt.Errorf("%q only means something with --subagent-pool", keepMainAccount)
		}
		return false, nil
	}
	if hasAccount && !isKeep {
		return true, fmt.Errorf("--subagent-pool changes only the subagent pool, so it cannot be combined with an <account>; leave the account out, or switch the account in a separate call")
	}
	pool, _ := cmd.Flags().GetString("subagent-pool")
	pool = strings.TrimSpace(pool)
	switch strings.ToLower(pool) {
	case "":
		return true, fmt.Errorf("--subagent-pool needs a pool name, \"anthropic\" or \"same\"")
	case "same":
		pool = ""
	}
	req.AccountId = ""
	req.SubagentPool = proto.String(pool)
	return true, nil
}

// subagentSwitchNotice is the line printed after a subagent pool change. The
// daemon's notice says the chat restarted; this repeats it in the CLI's own
// words so a daemon whose notice is silent about it still tells the operator.
func subagentSwitchNotice(daemonNotice string) string {
	const restart = "the chat restarts to apply it"
	if strings.Contains(strings.ToLower(daemonNotice), "restart") {
		return daemonNotice
	}
	if daemonNotice == "" {
		return "Subagent pool changed; " + restart + "."
	}
	return daemonNotice + "; " + restart + "."
}
