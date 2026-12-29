package session

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// stackOnDefault is the argument that takes a session off the PR it is on.
const stackOnDefault = "default"

// sessionStackOnCmd builds `boss session stack-on`.
func (g *Group) sessionStackOnCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stack-on <session-id> <pr-number|default>",
		Short: "Stack a session's pull request on another open one",
		Long: "Move a session's branch and pull request onto another open pull request, for work that needs " +
			"code only that one has. Pass default to take it off again. Commit and push first. Local daemon only.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runSessionStackOn(cmd, args[0], args[1])
		},
	}
}

func (g *Group) runSessionStackOn(cmd *cobra.Command, sessionID, target string) error {
	var number int32
	if target != stackOnDefault {
		n, err := strconv.ParseInt(strings.TrimPrefix(target, "#"), 10, 32)
		if err != nil || n <= 0 {
			return fmt.Errorf("%q is not a pull request number or %q", target, stackOnDefault)
		}
		number = int32(n)
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	ctx := context.Background()
	sessionID, err = cliutil.ResolveSessionID(c, ctx, sessionID)
	if err != nil {
		return err
	}
	sess, err := c.UpdateSession(ctx, &pb.UpdateSessionRequest{Id: sessionID, StackOn: &pb.StackOnRequest{
		PrNumber:        number,
		CallerSessionId: g.Getenv("BOSS_SESSION_ID"),
	}})
	if err != nil {
		return fmt.Errorf("stack session: %w", err)
	}
	on := sess.GetBaseBranch()
	if number != 0 {
		on = fmt.Sprintf("#%d (%s)", number, on)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Session %s is now on %s.\n", sess.GetId(), on)
	return err
}
