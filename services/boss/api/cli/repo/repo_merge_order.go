package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

func (g *Group) mergeOrderCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "merge-order <repo-id>",
		Short: "Show, or merge in, the order that needs the fewest rebases",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runMergeOrder(cmd, args[0])
		},
	}
	c.Flags().Bool("run", false, "Merge everything that is ready, in this order, in the background")
	c.Flags().Bool("stop", false, "End the run after the merge it is making")
	c.Flags().Bool(cliutil.JSONFlagName, false, "Print the order as JSON")
	c.MarkFlagsMutuallyExclusive("run", "stop")
	return c
}

func (g *Group) runMergeOrder(cmd *cobra.Command, repoID string) error {
	run, _ := cmd.Flags().GetBool("run")
	stop, _ := cmd.Flags().GetBool("stop")
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	ctx := context.Background()
	resp := &pb.GetMergeOrderResponse{}
	if !stop {
		if resp, err = c.GetMergeOrder(ctx, repoID); err != nil {
			return fmt.Errorf("get merge order: %w", err)
		}
	}
	if stop || run {
		req := &pb.RunMergeOrderRequest{RepoId: repoID, ShouldStop: stop}
		for _, group := range resp.GetOrder().GetGroups() {
			for _, item := range group.GetItems() {
				req.Picks = append(req.Picks, &pb.MergePick{SessionId: item.GetSessionId(), ExpectedHeadSha: item.GetHeadSha()})
			}
		}
		if run && len(req.GetPicks()) == 0 {
			return errors.New("nothing is ready to merge")
		}
		order, err := c.RunMergeOrder(ctx, req)
		if err != nil {
			return fmt.Errorf("run merge order: %w", err)
		}
		resp = &pb.GetMergeOrderResponse{Order: order}
	}
	if asJSON {
		out, err := protojson.MarshalOptions{Multiline: true, UseProtoNames: true}.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(out))
		return err
	}
	if resp.GetLastRun() != nil {
		if err := printMergeOrder(cmd.OutOrStdout(), "Last run", resp.GetLastRun()); err != nil {
			return err
		}
	}
	title := "Ready to merge"
	if resp.GetOrder().GetIsRunning() {
		title = "Merging now"
	}
	return printMergeOrder(cmd.OutOrStdout(), title, resp.GetOrder())
}

func printMergeOrder(w io.Writer, title string, order *pb.MergeOrder) error {
	var out strings.Builder
	fmt.Fprintf(&out, "%s\n", title)
	if len(order.GetGroups()) == 0 {
		out.WriteString("  Nothing\n")
	}
	for i, group := range order.GetGroups() {
		fmt.Fprintf(&out, "  %d. %s\n", i+1, mergeGroupTitles[group.GetKind()])
		for _, item := range group.GetItems() {
			fmt.Fprintf(&out, "     #%d%s\n", item.GetPrNumber(), mergeItemNote(item))
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

var mergeGroupTitles = map[pb.MergeOrderGroupKind]string{
	pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_INDEPENDENT: "No conflicts",
	pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_STACK:       "Stacked, merges together",
	pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_OVERLAPPING: "Change the same code",
}

// mergeItemNote says what a run did with item, else what its merge needs.
func mergeItemNote(item *pb.MergeOrderItem) string {
	switch item.GetState() {
	case pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_MERGED:
		return "  merged"
	case pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_MERGING:
		return "  merging"
	case pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_WAITING:
		return "  waiting until it is ready again"
	case pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_SKIPPED:
		return "  skipped: " + mergeSkipWords[item.GetSkipReason()]
	case pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_UNSPECIFIED, pb.MergeOrderItemState_MERGE_ORDER_ITEM_STATE_PLANNED:
	}
	var notes []string
	if n := item.GetNeedsPrNumber(); n != 0 {
		notes = append(notes, fmt.Sprintf("needs #%d", n))
	}
	if after := item.GetRebaseAfterPrNumbers(); len(after) > 0 {
		names := make([]string, len(after))
		for i, n := range after {
			names[i] = fmt.Sprintf("#%d", n)
		}
		notes = append(notes, "rebased after "+strings.Join(names, ", "))
	}
	if len(notes) == 0 {
		return ""
	}
	return "  " + strings.Join(notes, "; ")
}

var mergeSkipWords = map[pb.MergeSkipReason]string{
	pb.MergeSkipReason_MERGE_SKIP_REASON_FAILED:        "its checks failed or its conflicts could not be solved",
	pb.MergeSkipReason_MERGE_SKIP_REASON_NEEDS_PERSON:  "it needs you",
	pb.MergeSkipReason_MERGE_SKIP_REASON_NEEDS_SKIPPED: "the one it is stacked on was skipped",
	pb.MergeSkipReason_MERGE_SKIP_REASON_CLOSED:        "it was closed",
	pb.MergeSkipReason_MERGE_SKIP_REASON_TIMED_OUT:     "it was not ready again in time",
	pb.MergeSkipReason_MERGE_SKIP_REASON_REFUSED:       "the merge was refused",
	pb.MergeSkipReason_MERGE_SKIP_REASON_STOPPED:       "the run was stopped",
}
