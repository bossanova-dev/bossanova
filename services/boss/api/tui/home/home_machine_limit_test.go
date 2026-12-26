package home

import (
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type refusedMachineClient struct {
	Client
	state *pb.GetAuthStateResponse
}

func (c refusedMachineClient) GetAuthState(context.Context) (*pb.GetAuthStateResponse, error) {
	return c.state, nil
}

func TestHomeCloudGateFreePlanIsSilentUntilThisMachineIsRefused(t *testing.T) {
	client := refusedMachineClient{state: &pb.GetAuthStateResponse{}}
	h := NewModel(client, context.Background(), nil)
	h.SetCloudSubscription(&fakeHomeCloudAccessClient{}, "bossanova://billing/return", "bossanova://billing/cancel")
	h.Loading = false
	h.LoggedIn = true
	h.RepoCount = 1

	model, _ := h.Update(cloudAccessMsg{Status: &pb.CloudAccessStatus{
		State:      pb.CloudAccessState_CLOUD_ACCESS_STATE_NEEDS_SUBSCRIPTION,
		IsFreeTier: true,
	}})
	h = model.(Model)
	if content := h.View().Content; strings.Contains(content, "Bossanova Cloud requires") {
		t.Fatalf("free plan must not show the subscription line: %s", content)
	}

	client.state = &pb.GetAuthStateResponse{IsOverDaemonLimit: true, MaxDaemonCount: 2}
	h.Client = client
	model, recheck := h.Update(fetchMachineLimit(h.Client, h.Ctx)())
	h = model.(Model)
	content := h.View().Content
	for _, want := range []string{"Free covers 2 machines", "Type u to start Cloud."} {
		if !strings.Contains(content, want) {
			t.Errorf("refused machine line missing %q: %s", want, content)
		}
	}
	if recheck == nil {
		t.Error("a refused machine must be checked again")
	}

	model, recheck = h.Update(machineLimitMsg{})
	h = model.(Model)
	if content := h.View().Content; strings.Contains(content, "Free covers") || recheck != nil {
		t.Errorf("admitted machine must clear the line and stop checking: %s", content)
	}
}
