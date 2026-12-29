package repo

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	lookAfterFlag      = "look-after-prs"
	lookAfterStepsFlag = "look-after-steps"
)

func addLookAfterFlags(update *cobra.Command) {
	update.Flags().String(lookAfterFlag, "", "Look after your open pull requests that no session made: all, none, or the numbers of some, comma separated (this computer only)")
	update.Flags().StringSlice(lookAfterStepsFlag, nil, "What is done for them, comma separated: fix (failing checks and conflicts, pushed to their branches), review, drafts (drafts too), teammates (review other people's, never push); replaces the current list")
}

func lookAfterChanged(cmd *cobra.Command) bool {
	return cmd.Flags().Changed(lookAfterFlag) || cmd.Flags().Changed(lookAfterStepsFlag)
}

// setLookAfter fills the whole setting in: the flags change part of it, and the
// daemon takes it as one.
func setLookAfter(ctx context.Context, cmd *cobra.Command, c Client, req *pb.UpdateRepoRequest) error {
	repos, err := c.ListRepos(ctx)
	if err != nil {
		return fmt.Errorf("list repos: %w", err)
	}
	i := slices.IndexFunc(repos, func(r *pb.Repo) bool { return r.GetId() == req.GetId() })
	if i < 0 {
		return fmt.Errorf("repository %q not found; run boss repo ls to see registered repositories", req.GetId())
	}
	req.LookAfterPrs, err = lookAfterFromFlags(cmd, repos[i].GetLookAfterPrs())
	return err
}

func lookAfterFromFlags(cmd *cobra.Command, current *pb.LookAfterPRs) (*pb.LookAfterPRs, error) {
	next := &pb.LookAfterPRs{}
	if current != nil {
		next = proto.CloneOf(current)
	}
	if cmd.Flags().Changed(lookAfterFlag) {
		value, _ := cmd.Flags().GetString(lookAfterFlag)
		next.ChosenPrNumbers = nil
		switch value {
		case "all":
			next.Choice = pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL
		case "none":
			next.Choice = pb.LookAfterChoice_LOOK_AFTER_CHOICE_NONE
		default:
			next.Choice = pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN
			for part := range strings.SplitSeq(value, ",") {
				number, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(part), "#"), 10, 32)
				if err != nil || number < 1 {
					return nil, fmt.Errorf("invalid --%s %q (use all, none, or pull request numbers such as 12,15)", lookAfterFlag, value)
				}
				next.ChosenPrNumbers = append(next.ChosenPrNumbers, int32(number))
			}
		}
	}
	if cmd.Flags().Changed(lookAfterStepsFlag) {
		steps, _ := cmd.Flags().GetStringSlice(lookAfterStepsFlag)
		next.ShouldFix, next.ShouldReview, next.ShouldIncludeDrafts, next.ShouldReviewTeammates = false, false, false, false
		for _, step := range steps {
			switch strings.TrimSpace(step) {
			case "fix":
				next.ShouldFix = true
			case "review":
				next.ShouldReview = true
			case "drafts":
				next.ShouldIncludeDrafts = true
			case "teammates":
				next.ShouldReviewTeammates = true
			default:
				return nil, fmt.Errorf("invalid --%s %q (use fix, review, drafts and teammates)", lookAfterStepsFlag, step)
			}
		}
	}
	return next, nil
}

// lookAfterText is the setting in the words of the flags that change it.
func lookAfterText(settings *pb.LookAfterPRs) string {
	var which string
	switch settings.GetChoice() {
	case pb.LookAfterChoice_LOOK_AFTER_CHOICE_NONE:
		return "none"
	case pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL:
		which = "all"
	case pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN:
		numbers := make([]string, len(settings.GetChosenPrNumbers()))
		for i, number := range settings.GetChosenPrNumbers() {
			numbers[i] = "#" + strconv.Itoa(int(number))
		}
		which = strings.Join(numbers, ", ")
	default:
		return fmt.Sprintf("not decided (%d open)", settings.GetWaitingCount())
	}
	steps := lookAfterSteps(settings)
	if len(steps) == 0 {
		return which
	}
	return which + " (" + strings.Join(steps, ", ") + ")"
}

func lookAfterSteps(settings *pb.LookAfterPRs) []string {
	steps := []string{}
	for _, step := range []struct {
		name string
		isOn bool
	}{
		{"fix", settings.GetShouldFix()},
		{"review", settings.GetShouldReview()},
		{"drafts", settings.GetShouldIncludeDrafts()},
		{"teammates", settings.GetShouldReviewTeammates()},
	} {
		if step.isOn {
			steps = append(steps, step.name)
		}
	}
	return steps
}

// lookAfterSettings is the setting in `boss repo show --json`.
type lookAfterSettings struct {
	Choice       string   `json:"choice"`
	Chosen       []int32  `json:"chosen,omitempty"`
	Steps        []string `json:"steps"`
	WaitingCount int32    `json:"waitingCount"`
}

func lookAfterJSON(settings *pb.LookAfterPRs) lookAfterSettings {
	choice := strings.ToLower(strings.TrimPrefix(settings.GetChoice().String(), "LOOK_AFTER_CHOICE_"))
	if settings.GetChoice() == pb.LookAfterChoice_LOOK_AFTER_CHOICE_UNSPECIFIED {
		choice = "undecided"
	}
	return lookAfterSettings{Choice: choice, Chosen: settings.GetChosenPrNumbers(), Steps: lookAfterSteps(settings), WaitingCount: settings.GetWaitingCount()}
}
