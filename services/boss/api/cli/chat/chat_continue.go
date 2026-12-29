package chat

import (
	"context"
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ContinueCmd is `boss chat continue`, which the root adds to the chat group.
func ContinueCmd(newClient cliutil.ClientFactory[ContinueClient]) *cobra.Command {
	cont := &cobra.Command{
		Use:   "continue <session-id>",
		Short: "Let another agent go on with a chat",
		Long: "Let another agent go on with a chat.\n\n" +
			"The present agent is stopped, and the new one is given the ticket, the changes, the last test run, " +
			"what people decided and the end of the conversation. The chat keeps its id and its history.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newClient(cmd)
			if err != nil {
				return err
			}
			return chatContinue(cmd.Context(), c, cmd, args[0])
		},
	}
	cont.Flags().String("with", "", "Agent that takes over, such as codex (required)")
	cont.Flags().String("chat", "", "One of the session's chats (empty is its main one)")
	cont.Flags().String("account", "", "Account id or label for the new agent (empty picks its best one)")
	cont.Flags().Bool("force", false, "Stop the present agent in the middle of a turn")
	_ = cont.MarkFlagRequired("with")
	return cont
}

// ContinueClient is the transport surface of `boss chat continue`.
type ContinueClient interface {
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
	SwitchSessionAgentAccount(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error)
}

func chatContinue(ctx context.Context, c ContinueClient, cmd *cobra.Command, sessionID string) error {
	flag := func(name string) string {
		value, _ := cmd.Flags().GetString(name)
		return value
	}
	force, _ := cmd.Flags().GetBool("force")
	chatID := flag("chat")
	if chatID == "" {
		target, err := resolveChatTarget(ctx, c, sessionID)
		if err != nil {
			return err
		}
		chatID = target.AgentSessionID
	}
	resp, err := c.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{
		SessionId: sessionID, AgentSessionId: proto.String(chatID),
		ContinueWithAgent: flag("with"), AccountId: flag("account"), Force: force,
	})
	if err != nil {
		if rpcerr.KindOf(err) == rpcerr.FailedPrecondition && !force {
			return fmt.Errorf("continue chat: %w\nuse --force to stop an agent that is still working", err)
		}
		return fmt.Errorf("continue chat: %w", err)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), resp.GetNoticeText())
	return nil
}
