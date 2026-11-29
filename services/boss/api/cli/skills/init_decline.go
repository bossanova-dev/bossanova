package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// SetupDecisionClient is the optional daemon surface consumed by `boss init decline`.
// Keeping it outside skills.Client keeps skills.Client within its interface budget.
type SetupDecisionClient interface {
	SetSetupCheckDecision(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error)
}

func (g *Group) initDeclineCmd() *cobra.Command {
	var reason string
	var dir string
	var undo bool

	cmd := &cobra.Command{
		Use:   "decline <check-id>",
		Short: "Decline a setup check recommendation or clear an existing decline",
		Long: "Record a remembered decision to decline a setup check, or clear an existing decline with --undo.\n\n" +
			"The daemon routes machine-area checks to machine settings (settings.json) and all other\n" +
			"checks to the registered repository's .boss-project.json so the team shares the decision.\n" +
			"Writes are idempotent: repeating a decline with the same reason or clearing a check that\n" +
			"is not declined changes no files and exits 0.",
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return g.runInitDecline(c, args[0], reason, dir, undo)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "Why this setup check is being declined (required unless --undo is set)")
	cmd.Flags().StringVar(&dir, "dir", "", "Repository directory (default: the working directory)")
	cmd.Flags().BoolVar(&undo, "undo", false, "Clear an existing decline for this setup check")
	return cmd
}

func (g *Group) runInitDecline(cmd *cobra.Command, rawCheckID, reason, dir string, undo bool) error {
	checkID := strings.TrimSpace(rawCheckID)
	if checkID == "" {
		return errors.New("check id is required")
	}
	trimmedReason := strings.TrimSpace(reason)
	if !undo && trimmedReason == "" {
		return errors.New("--reason is required when declining a setup check")
	}
	if undo && trimmedReason != "" {
		return errors.New("--reason cannot be used with --undo")
	}

	workspacePath, err := resolveInitCheckWorkspacePath(cmd, dir)
	if err != nil {
		return err
	}

	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	decisionClient, ok := client.(SetupDecisionClient)
	if !ok {
		return errors.New("daemon client does not support setup check decisions")
	}

	action := pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE
	if undo {
		action = pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR
	}
	resp, err := decisionClient.SetSetupCheckDecision(commandContext(cmd), &pb.SetSetupCheckDecisionRequest{
		CheckId:       checkID,
		Action:        action,
		Reason:        trimmedReason,
		WorkspacePath: workspacePath,
	})
	if err != nil {
		return err
	}

	_, err = io.WriteString(cmd.OutOrStdout(), formatSetupCheckDecisionOutput(checkID, undo, resp))
	return err
}

func formatSetupCheckDecisionOutput(checkID string, undo bool, resp *pb.SetSetupCheckDecisionResponse) string {
	if !resp.GetIsChanged() {
		if undo {
			return fmt.Sprintf("%s was not declined\n", checkID)
		}
		return fmt.Sprintf("%s was already declined\n", checkID)
	}

	scope := setupCheckDecisionScopeLabel(resp.GetScope())
	var b strings.Builder
	if undo {
		fmt.Fprintf(&b, "Cleared decline for %s (%s): wrote %s\n", checkID, scope, resp.GetWrittenPath())
		if resp.GetScope() == pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO {
			b.WriteString("Commit it to share the change with your team.\n")
		}
		return b.String()
	}

	fmt.Fprintf(&b, "Declined %s (%s): wrote %s\n", checkID, scope, resp.GetWrittenPath())
	if resp.GetScope() == pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO {
		b.WriteString("Commit it to share the decision with your team.\n")
	}
	return b.String()
}

func setupCheckDecisionScopeLabel(s pb.SetupCheckDecisionScope) string {
	switch s {
	case pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO:
		return "repo"
	case pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE:
		return "machine"
	default:
		return "unknown"
	}
}
