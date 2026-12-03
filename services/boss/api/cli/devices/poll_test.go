package devices

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type pollingDeviceClient struct {
	deviceCommandStub
	polls int
}

func (s *pollingDeviceClient) GetDeviceJoinRequest(context.Context, *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error) {
	s.polls++
	updated := proto.Clone(s.join).(*pb.LocalDeviceJoinRequest)
	updated.Code = "012345"
	updated.State = "revealed"
	return &pb.GetLocalDeviceJoinRequestResponse{JoinRequest: updated}, nil
}
func TestDeviceRequestDisplaysCodeFromStatusPoll_DeviceRoster_AC284904(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &pollingDeviceClient{deviceCommandStub: deviceCommandStub{join: &pb.LocalDeviceJoinRequest{Id: "join", RequesterPayload: "payload", State: "pending", ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}}}
		cmd := New(func(*cobra.Command) (Client, error) { return s, nil })
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"request"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if s.polls != 1 || !strings.Contains(out.String(), "Comparison code: 012345") {
			t.Fatalf("polls=%d out=%q", s.polls, out.String())
		}
	})
}
