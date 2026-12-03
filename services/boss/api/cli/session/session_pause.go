package session

import (
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func (g *Group) sessionAutomationCmd(enabled bool) *cobra.Command {
	action, short := "pause", "Pause automatic repair on a session"
	if enabled {
		action, short = "resume", "Resume automatic repair on a session"
	}
	cmd := &cobra.Command{
		Use: action + " <session-id>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
			c, err := g.newClient(cmd)
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, err)
			}
			id, err := cliutil.ResolveSessionID(c, cmd.Context(), args[0])
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, err)
			}
			var sess *pb.Session
			if enabled {
				sess, err = c.ResumeSession(cmd.Context(), id)
			} else {
				sess, err = c.PauseSession(cmd.Context(), id)
			}
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("%s automatic repair: %w", action, err))
			}
			if asJSON {
				return cliutil.EmitJSON(cmd, sessionShowJSON{Session: newSessionDetailJSON(sess)})
			}
			if enabled {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Automatic repair resumed for %s.\n", id)
			} else {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Automatic repair paused for %s. Manual repair still runs; resume with boss session resume %s.\n", id, id)
			}
			return err
		},
	}
	cmd.Flags().Bool(cliutil.JSONFlagName, false, "Emit the session as JSON instead of text")
	return cmd
}
