package repo

import (
	"bytes"
	"context"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type mergeOrderClient struct {
	Client
	ran *pb.RunMergeOrderRequest
}

func (c *mergeOrderClient) GetMergeOrder(context.Context, string) (*pb.GetMergeOrderResponse, error) {
	return &pb.GetMergeOrderResponse{Order: &pb.MergeOrder{Groups: []*pb.MergeOrderGroup{
		{Kind: pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_STACK, Items: []*pb.MergeOrderItem{
			{SessionId: "a", PrNumber: 660, HeadSha: "h1"}, {SessionId: "b", PrNumber: 661, HeadSha: "h2", NeedsPrNumber: 660},
		}},
		{Kind: pb.MergeOrderGroupKind_MERGE_ORDER_GROUP_KIND_OVERLAPPING, Items: []*pb.MergeOrderItem{
			{SessionId: "c", PrNumber: 652, HeadSha: "h3"}, {SessionId: "d", PrNumber: 669, HeadSha: "h4", RebaseAfterPrNumbers: []int32{652}},
		}},
	}}}, nil
}

func (c *mergeOrderClient) RunMergeOrder(_ context.Context, req *pb.RunMergeOrderRequest) (*pb.MergeOrder, error) {
	c.ran = req
	return &pb.MergeOrder{IsRunning: true}, nil
}

func TestMergeOrderCommand_Sessions_AC559608(t *testing.T) {
	c := &mergeOrderClient{}
	g := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{})
	call := func(args ...string) string {
		var out bytes.Buffer
		cmd := g.mergeOrderCommand()
		cmd.SetOut(&out)
		cmd.SetArgs(append(args, "r"))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	want := `Ready to merge
  1. Stacked, merges together
     #660
     #661  needs #660
  2. Change the same code
     #652
     #669  rebased after #652
`
	if got := call(); got != want || c.ran != nil {
		t.Errorf("printed\n%s\nwant\n%s\nran %v", got, want, c.ran)
	}
	call("--run")
	if picks := c.ran.GetPicks(); len(picks) != 4 || picks[3].GetSessionId() != "d" || picks[3].GetExpectedHeadSha() != "h4" {
		t.Errorf("picks = %v; want all four at the commits shown", picks)
	}
}
