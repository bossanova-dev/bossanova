package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

func (g *Group) runRepoFactory(cmd *cobra.Command, repoID string) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	c, err := g.newClient(cmd)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := c.GetRepoFactory(ctx, repoID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("get repo factory: %w", err))
	}
	if resp == nil {
		resp = &pb.GetRepoFactoryResponse{}
	}
	if asJSON {
		return emitRepoFactoryJSON(cmd, resp)
	}
	printRepoFactory(cmd.OutOrStdout(), c, repoID, resp)
	return nil
}

func emitRepoFactoryJSON(cmd *cobra.Command, resp *pb.GetRepoFactoryResponse) error {
	raw, err := protojson.MarshalOptions{
		UseProtoNames:     true,
		EmitDefaultValues: true,
	}.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal repo factory JSON: %w", err)
	}
	return cliutil.EmitJSON(cmd, json.RawMessage(raw))
}

func printRepoFactory(w io.Writer, c Client, repoID string, resp *pb.GetRepoFactoryResponse) {
	_, _ = fmt.Fprintln(w, "Stages")
	for _, stage := range resp.GetStages() {
		printRepoFactoryStage(w, stage)
	}

	printRepoFactoryTracker(w, resp.GetTracker())

	settings := resp.GetSettings()
	_, _ = fmt.Fprintln(w, "Defaults")
	_, _ = fmt.Fprintf(w, "  Strategy:               %s\n", mergeStrategyWord(settings.GetMergeStrategy()))
	_, _ = fmt.Fprintf(w, "  Mark ready on green:    %v\n", settings.GetCanAutoMerge())
	_, _ = fmt.Fprintf(w, "  Auto-merge Dependabot:  %v\n", settings.GetCanAutoMergeDependabot())
	_, _ = fmt.Fprintf(w, "  Automatic repair:       %v\n", settings.GetCanAutoRepair())
	if _, remote := c.(*cloudrpc.RemoteClient); !remote {
		_, _ = fmt.Fprintf(w, "  Trusted:                %v\n", settings.GetIsTrusted())
	}

	displayRepoID := settings.GetId()
	if displayRepoID == "" {
		displayRepoID = repoID
	}
	_, _ = fmt.Fprintln(w, "Change a stage:    boss cron enable <cron-id> / boss cron disable <cron-id>")
	_, _ = fmt.Fprintf(w, "Change a default:  boss repo update %s --auto-merge | --no-auto-repair | --merge-strategy …\n", displayRepoID)
	_, _ = fmt.Fprintln(w, "Add a missing stage: boss init --cron <stage>   (from the repo checkout, e.g. boss init --cron retro)")
}

func printRepoFactoryStage(w io.Writer, stage *pb.RepoFactoryStage) {
	if stage == nil {
		return
	}
	jobs := stage.GetCronJobs()
	switch stage.GetState() {
	case pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING:
		_, _ = fmt.Fprintf(w, "  %-7s not set up\n", stage.GetStage())
	case pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED:
		if len(jobs) == 0 {
			_, _ = fmt.Fprintf(w, "  %-7s on\n", stage.GetStage())
			return
		}
		for _, job := range jobs {
			status := "on"
			if !job.GetIsEnabled() {
				status = "off"
			}
			_, _ = fmt.Fprintln(w, formatStageJobLine(stage.GetStage(), status, job, ""))
		}
	case pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED:
		status, suffix := disabledStageCopy(stage)
		if len(jobs) == 0 {
			if suffix != "" {
				_, _ = fmt.Fprintf(w, "  %-7s %-8s  %s\n", stage.GetStage(), status, suffix)
				return
			}
			_, _ = fmt.Fprintf(w, "  %-7s %s\n", stage.GetStage(), status)
			return
		}
		for _, job := range jobs {
			_, _ = fmt.Fprintln(w, formatStageJobLine(stage.GetStage(), status, job, suffix))
		}
	default:
		_, _ = fmt.Fprintf(w, "  %-7s not set up\n", stage.GetStage())
	}
}

func disabledStageCopy(stage *pb.RepoFactoryStage) (status, suffix string) {
	if failures := stage.GetPreflightFailures(); len(failures) > 0 {
		return "off", "gate preflight: " + strings.Join(failures, "; ")
	}
	if stage.GetIsPreflightChecked() {
		return "off (turned off; its gate preflight passes now)", ""
	}
	return "off (turned off by hand)", ""
}

func formatStageJobLine(stageName, status string, job *pb.CronJob, suffix string) string {
	parts := []string{fmt.Sprintf("  %-7s %-8s", stageName, status)}
	if name := job.GetName(); name != "" {
		parts = append(parts, name)
	}
	if id := job.GetId(); id != "" {
		parts = append(parts, id)
	}
	if schedule := job.GetSchedule(); schedule != "" {
		parts = append(parts, schedule)
	}
	if agent := projectconfig.EffectiveAgent(job.GetAgentName()); agent != "" {
		parts = append(parts, agent)
	}
	if managedBy := job.GetManagedBy(); managedBy != "" {
		parts = append(parts, managedBy)
	}
	if suffix != "" {
		parts = append(parts, suffix)
	}
	return strings.Join(parts, "  ")
}

func mergeStrategyWord(s pb.MergeStrategy) string {
	switch s {
	case pb.MergeStrategy_MERGE_STRATEGY_MERGE:
		return "merge"
	case pb.MergeStrategy_MERGE_STRATEGY_REBASE:
		return "rebase"
	case pb.MergeStrategy_MERGE_STRATEGY_SQUASH:
		return "squash"
	default:
		return "unset"
	}
}

const trackerChangeHint = "set adapters.tracker in .boss-skills.json, or run boss init --tracker linear|github in the checkout"

func printRepoFactoryTracker(w io.Writer, tracker *pb.RepoFactoryTracker) {
	_, _ = fmt.Fprintln(w, "Tracker")
	if tracker == nil {
		_, _ = fmt.Fprintln(w, "  not reported by this daemon")
		return
	}
	if errMsg := tracker.GetErrorMessage(); errMsg != "" {
		_, _ = fmt.Fprintf(w, "  unknown: %s\n", errMsg)
		_, _ = fmt.Fprintf(w, "  Change: %s\n", trackerChangeHint)
		return
	}
	_, _ = fmt.Fprintf(w, "  %s  (%s)\n", tracker.GetTracker(), trackerReasonText(tracker.GetReason(), tracker.GetGithubRepository()))
	_, _ = fmt.Fprintf(w, "  Change: %s\n", trackerChangeHint)
}

func trackerReasonText(reason, githubRepo string) string {
	switch reason {
	case "explicit":
		return "set by adapters.tracker in .boss-skills.json"
	case "declared-block":
		return "the only trackerConfig block in .boss-skills.json"
	case "multiple-blocks-default":
		return "several trackerConfig blocks, so the default linear"
	case "env-override":
		return "the TRACKER environment value"
	case "linear-api-key":
		return "a Linear API key is configured for this repository"
	case "linear-mcp":
		return "a Linear MCP server is configured"
	case "github-origin":
		if githubRepo != "" {
			return "the origin is on GitHub: " + githubRepo
		}
		return "the origin is on GitHub"
	case "default":
		return "nothing else matched, so the default linear"
	default:
		return reason
	}
}
