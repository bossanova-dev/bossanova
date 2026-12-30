package home

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type refusedMachineClient struct {
	Client
	state *pb.GetAuthStateResponse
	taken *int
}

func (c refusedMachineClient) TakeFreePlace(context.Context) error {
	*c.taken++
	return nil
}

func (c refusedMachineClient) GetAuthState(context.Context) (*pb.GetAuthStateResponse, error) {
	return c.state, nil
}

func TestHomeOffersTheFreePlaceToARefusedMachine_Billing_AC564303(t *testing.T) {
	taken := 0
	client := refusedMachineClient{state: &pb.GetAuthStateResponse{}, taken: &taken}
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

	client.state = &pb.GetAuthStateResponse{IsOverDaemonLimit: true, MaxDaemonCount: 1, PlaceHolderHostname: "studio-mac"}
	h.Client = client
	model, recheck := h.Update(fetchMachineLimit(h.Client, h.Ctx)())
	h = model.(Model)
	content := h.View().Content
	for _, want := range []string{"studio-mac has the place", "Type i to use this one instead", "u to start Cloud"} {
		if !strings.Contains(content, want) {
			t.Errorf("refused machine line missing %q: %s", want, content)
		}
	}
	if recheck == nil {
		t.Error("a refused machine must be checked again")
	}

	model, take := h.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model, _ = model.(Model).Update(take())
	if content := model.(Model).View().Content; taken != 1 || strings.Contains(content, "has the place") || !strings.Contains(content, "show this computer now") {
		t.Errorf("i must take the place and say so: %d taken: %s", taken, content)
	}

	model, recheck = h.Update(machineLimitMsg{})
	h = model.(Model)
	if content := h.View().Content; strings.Contains(content, "Free covers") || recheck != nil {
		t.Errorf("admitted machine must clear the line and stop checking: %s", content)
	}
}
