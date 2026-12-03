package skills

import (
	"context"
	"errors"
	"fmt"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
	"github.com/spf13/cobra"
)

// SetupApplyClient is the optional host-local setup apply surface.
type SetupApplyClient interface {
	ApplySetupCheck(context.Context, *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error)
}

func (g *Group) initApplyCmd() *cobra.Command {
	var dir string
	var asJSON bool
	cmd := &cobra.Command{Use: "apply <check-id>", Short: "Apply one deterministic setup fix or report its required action", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return g.runInitApply(cmd, args[0], dir, asJSON) }}
	cmd.Flags().StringVar(&dir, "dir", "", "Repository directory (default: the working directory)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit the apply response as JSON matching apply_setup_check")
	return cmd
}

func (g *Group) runInitApply(cmd *cobra.Command, checkID, dir string, asJSON bool) error {
	if strings.TrimSpace(checkID) == "" {
		return errors.New("check id is required")
	}
	workspace, err := resolveInitCheckWorkspacePath(cmd, dir)
	if err != nil {
		return err
	}
	factory := g.newClient
	if g.Config.NewSetupCheckClient != nil {
		factory = g.Config.NewSetupCheckClient
	}
	client, err := factory(cmd)
	if err != nil {
		return err
	}
	applier, ok := client.(SetupApplyClient)
	if !ok {
		return errors.New("daemon client does not support setup fixes")
	}
	resp, err := applier.ApplySetupCheck(commandContext(cmd), &pb.ApplySetupCheckRequest{CheckId: checkID, WorkspacePath: workspace})
	if err != nil {
		if remoteURL(cmd) != "" || hostDestination(cmd) != "" || !isDaemonUnreachableErr(err) {
			return err
		}
		check := g.unreachableDaemonSetupChecks().GetChecks()[0]
		resp = &pb.ApplySetupCheckResponse{Outcome: pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND, Check: check, Fix: check.GetFix(), Detail: check.GetEvidence()}
	}
	if asJSON {
		data, err := bossmcp.MarshalSetupCheckApply(resp)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), renderSetupCheckApply(resp))
	return err
}

func renderSetupCheckApply(resp *pb.ApplySetupCheckResponse) string {
	id := resp.GetCheck().GetId()
	fix := formatSetupCheckFix(resp.GetFix())
	var line string
	switch resp.GetOutcome() {
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_APPLIED:
		line = "Applied " + id
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK:
		line = id + " is already OK"
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_WRITTEN_TO_CHECKOUT:
		line = "Written to checkout: " + id
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_AGENT_TASK:
		line = "Not applied: " + id + " is an agent task"
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND:
		line = "Not applied: run " + fix
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_NEEDS_HUMAN:
		line = "Not applied: " + id + " needs you: " + fix
	case pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_BLOCKED:
		line = "Not applied: " + id + " is blocked"
	default:
		line = "Not applied: " + id
	}
	return fmt.Sprintf("%s\n  detail: %s\n  fix: %s\n  status after: %s\n", line, resp.GetDetail(), fix, setupCheckStatusLabel(resp.GetCheck().GetStatus()))
}
