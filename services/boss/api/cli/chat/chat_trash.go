package chat

import (
	"context"
	"fmt"
	"text/tabwriter"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// chatTrashClient is the client surface the `boss chat trash` commands need.
type chatTrashClient interface {
	cliutil.SessionLister
	ListTrashedChats(context.Context, string) ([]*pb.AgentChat, error)
	RestoreChat(context.Context, string, string) (*pb.AgentChat, error)
}

func (g *group) chatTrashCmd() *cobra.Command {
	trash := &cobra.Command{
		Use:   "trash",
		Short: "List and restore a session's deleted chats",
		Long: "A deleted chat moves to its session's trash. Restore puts it back into the same session; " +
			"trashed chats are removed for good when their session is.",
	}

	ls := &cobra.Command{
		Use:     "ls <session-id>",
		Short:   "List a session's trashed chats",
		Args:    cobra.ExactArgs(1),
		Example: "  boss chat trash ls abc123",
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
			c, err := g.newClient(cmd)
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, err)
			}
			return chatTrashList(context.Background(), c, cmd, args[0])
		},
	}
	ls.Flags().Bool(cliutil.JSONFlagName, false, "Emit the trashed chats as JSON")

	restore := &cobra.Command{
		Use:     "restore <session-id> <chat-id>",
		Short:   "Put a trashed chat back into its session",
		Args:    cobra.ExactArgs(2),
		Example: "  boss chat trash restore abc123 0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0",
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
			c, err := g.newClient(cmd)
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, err)
			}
			return chatTrashRestore(context.Background(), c, cmd, args[0], args[1])
		},
	}
	restore.Flags().Bool(cliutil.JSONFlagName, false, "Emit the restored chat as JSON")

	trash.AddCommand(ls, restore)
	return trash
}

// chatTrashRow is one trashed chat in `boss chat trash ls --json`.
type chatTrashRow struct {
	AgentSessionID string `json:"agent_session_id"`
	Title          string `json:"title"`
	AgentName      string `json:"agent_name"`
	TrashedAt      string `json:"trashed_at"`
}

func chatTrashList(ctx context.Context, c chatTrashClient, cmd *cobra.Command, sessionArg string) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	sessionID, err := cliutil.ResolveSessionID(c, ctx, sessionArg)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	chats, err := c.ListTrashedChats(ctx, sessionID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("list trashed chats: %w", err))
	}
	rows := make([]chatTrashRow, len(chats))
	for i, chat := range chats {
		rows[i] = chatTrashRow{
			AgentSessionID: chat.GetAgentSessionId(),
			Title:          chat.GetTitle(),
			AgentName:      chat.GetAgentName(),
			TrashedAt:      chat.GetTrashedAt().AsTime().UTC().Format("2006-01-02T15:04:05Z"),
		}
	}
	if asJSON {
		return cliutil.EmitJSON(cmd, struct {
			SessionID string         `json:"session_id"`
			Chats     []chatTrashRow `json:"chats"`
		}{SessionID: sessionID, Chats: rows})
	}
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No trashed chats.")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "CHAT\tTITLE\tAGENT\tTRASHED")
	for _, row := range rows {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.AgentSessionID, row.Title, row.AgentName, row.TrashedAt)
	}
	return w.Flush()
}

func chatTrashRestore(ctx context.Context, c chatTrashClient, cmd *cobra.Command, sessionArg, agentSessionID string) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	sessionID, err := cliutil.ResolveSessionID(c, ctx, sessionArg)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	chat, err := c.RestoreChat(ctx, sessionID, agentSessionID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("restore chat: %w", err))
	}
	if asJSON {
		return cliutil.EmitJSON(cmd, struct {
			SessionID      string `json:"session_id"`
			AgentSessionID string `json:"agent_session_id"`
			Restored       bool   `json:"restored"`
		}{SessionID: sessionID, AgentSessionID: chat.GetAgentSessionId(), Restored: true})
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Chat %s restored to session %s.\n", chat.GetAgentSessionId(), sessionID)
	return nil
}
