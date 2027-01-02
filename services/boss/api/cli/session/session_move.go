package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const movePoll = 2 * time.Second

// sessionMoveClient moves sessions to another computer of the same person.
type sessionMoveClient interface {
	CheckSessionMoves(context.Context, *pb.CheckSessionMovesRequest) (*pb.CheckSessionMovesResponse, error)
	MoveSessionToComputer(ctx context.Context, sessionID, daemonID string) (*pb.Session, error)
}

// sessionMoveCmd builds `boss session move`.
func (g *Group) sessionMoveCmd() *cobra.Command {
	var to string
	var isCheck bool
	cmd := &cobra.Command{
		Use:   "move <session-id>",
		Short: "Move a session to another of your computers",
		Long: "Move a session, with its chats and its uncommitted work, to another of your computers. " +
			"Its agents stop here and go on there. A quick chat moves without files: what it changed " +
			"and did not push stays here. Local daemon only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if to == "" {
				return errors.New("--to is required: name the computer the session should go to")
			}
			return g.runSessionMove(cmd, args[0], to, isCheck)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "the computer to move it to, by name or id")
	cmd.Flags().BoolVar(&isCheck, "check", false, "only say whether it could move")
	return cmd
}

func (g *Group) runSessionMove(cmd *cobra.Command, ref, to string, isCheck bool) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	id, err := cliutil.ResolveSessionID(c, ctx, ref)
	if err != nil {
		return err
	}
	computers, err := g.ListComputers(cmd)
	if err != nil {
		return err
	}
	computer, err := computers.Find(to)
	if err != nil {
		return err
	}
	if isCheck {
		return checkSessionMove(cmd, c, id, computer)
	}
	if _, err := c.MoveSessionToComputer(ctx, id, computer.ID); err != nil {
		return fmt.Errorf("move session: %w", err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Moving to %s. It goes on by itself if you stop this command.\n", computer.Label())
	if err := waitUntilMoved(ctx, c, id); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "The session is on %s now.\n", computer.Label())
	return err
}

func checkSessionMove(cmd *cobra.Command, c sessionMoveClient, id string, computer freetier.Machine) error {
	resp, err := c.CheckSessionMoves(cmd.Context(), &pb.CheckSessionMovesRequest{TargetDaemonId: computer.ID, SessionIds: []string{id}})
	if err != nil {
		return fmt.Errorf("check session move: %w", err)
	}
	answer := "It can move to " + computer.Label() + "."
	for _, check := range resp.GetChecks() {
		if check.GetRefusal() != "" {
			answer = "It can't move to " + computer.Label() + ". " + check.GetRefusal()
		}
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), answer)
	return err
}

// waitUntilMoved returns once the session has left this computer.
func waitUntilMoved(ctx context.Context, c Client, id string) error {
	for {
		sess, err := c.GetSession(ctx, id, rpc.SessionReadOptions{})
		switch {
		case rpcerr.KindOf(err) == rpcerr.NotFound || sess.GetMove().GetState() == pb.SessionMoveState_SESSION_MOVE_STATE_GONE:
			return nil
		case err != nil:
			return fmt.Errorf("follow the move: %w", err)
		case sess.GetMove().GetState() == pb.SessionMoveState_SESSION_MOVE_STATE_FAILED:
			return fmt.Errorf("the session stays here: %s", sess.GetMove().GetError())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(movePoll):
		}
	}
}
