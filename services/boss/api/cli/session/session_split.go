package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// sessionSplitCmd builds `boss session split`.
func (g *Group) sessionSplitCmd() *cobra.Command {
	var finished string
	var isAskedFor bool
	cmd := &cobra.Command{
		Use:   "split [session-id]",
		Short: "End a session's pull request and go on in the next one",
		Long: "End the pull request of a session, by default the one it runs in, and go on in a new one " +
			"stacked on it. Commit and push first. Local daemon only.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(finished) == "" {
				return errors.New("--finished is required: say what the finished part does")
			}
			sess, err := g.changeParts(cmd, args, &pb.UpdateSessionRequest{Split: &pb.SplitSessionRequest{
				FinishedTitle: strings.TrimSpace(finished), CallerSessionId: g.Getenv("BOSS_SESSION_ID"), IsAskedFor: isAskedFor,
			}})
			if err != nil {
				return fmt.Errorf("split session: %w", err)
			}
			next := "Its pull request could not be opened yet: " + sess.GetBlockedReason()
			if sess.PrNumber != nil {
				next = fmt.Sprintf("Its pull request is #%d.", sess.GetPrNumber())
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%q is up for review on %s. You are now on %s, stacked on it. %s\n", finished, sess.GetBaseBranch(), sess.GetBranchName(), next)
			return err
		},
	}
	cmd.Flags().StringVar(&finished, "finished", "", "what the finished part does, as its pull request's title")
	cmd.Flags().BoolVar(&isAskedFor, "asked-for", false, "a person asked for this part (needed for a fifth and later)")
	return cmd
}

// sessionFoldCmd builds `boss session fold`.
func (g *Group) sessionFoldCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "fold [session-id]",
		Short: "Make one pull request of a session's parts again",
		Long:  "Undo every split of a session, by default the one it runs in, whose lower part is still open. Commit and push first. Local daemon only.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sess, err := g.changeParts(cmd, args, &pb.UpdateSessionRequest{Fold: &pb.FoldSessionRequest{CallerSessionId: g.Getenv("BOSS_SESSION_ID")}})
			if err != nil {
				return fmt.Errorf("fold session: %w", err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "The work is one pull request again: #%d on %s.\n", sess.GetPrNumber(), sess.GetBranchName())
			return err
		},
	}
}

// changeParts sends req for the session named in args, or the one the command
// runs in.
func (g *Group) changeParts(cmd *cobra.Command, args []string, req *pb.UpdateSessionRequest) (*pb.Session, error) {
	id := g.Getenv("BOSS_SESSION_ID")
	if len(args) > 0 {
		id = args[0]
	}
	if id == "" {
		return nil, errors.New("name a session, or run this inside one")
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if req.Id, err = cliutil.ResolveSessionID(c, ctx, id); err != nil {
		return nil, err
	}
	return c.UpdateSession(ctx, req)
}
