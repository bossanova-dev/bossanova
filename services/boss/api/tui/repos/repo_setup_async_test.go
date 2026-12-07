package repos

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupAsyncClient struct {
	setupScreenClient
	checks []*pb.SetupCheck
}

func (*setupAsyncClient) ListRepos(context.Context) ([]*pb.Repo, error) {
	return []*pb.Repo{{Id: "same", DisplayName: "current"}}, nil
}

func (c *setupAsyncClient) ListSetupChecks(context.Context, *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
	return &pb.ListSetupChecksResponse{Checks: c.checks}, nil
}

func TestRepoSetupRejectsPreviousGenerationMessages(t *testing.T) {
	for _, operation := range []string{"fields", "checks", "save", "browser"} {
		t.Run(operation, func(t *testing.T) {
			oldClient := &setupAsyncClient{
				setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: "setup_script", Value: "old"}}, updateErr: errors.New("old save error")},
				checks:            []*pb.SetupCheck{{Title: "old"}},
			}
			old := NewRepoSetupModel(oldClient, context.Background(), &pb.Repo{Id: "same"})
			var pending tea.Cmd
			switch operation {
			case "fields":
				pending = old.loadFields()
			case "checks":
				pending = old.loadChecks()
			case "save":
				_, pending = old.save(&pb.UpdateRepoRequest{Id: "same"})
			case "browser":
				pending = func() tea.Msg { _, cmd := old.updateKey(setupKey("m")); return cmd() }
			}
			currentClient := &setupAsyncClient{
				setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: "setup_script", Value: "current"}}},
				checks:            []*pb.SetupCheck{{Title: "current"}},
			}
			current := NewRepoSetupModel(currentClient, context.Background(), &pb.Repo{Id: "same", DisplayName: "current"})
			current, _ = setupStep(current, current.loadFields()())
			current, _ = setupStep(current, current.loadChecks()())
			next, cmd := current.Update(pending())
			current = next.(RepoSetupModel)
			if cmd != nil || current.err != nil || current.Done() || current.Repo().GetDisplayName() != "current" || current.fields[0].GetValue() != "current" || current.checks[0].GetTitle() != "current" {
				t.Fatalf("previous generation affected current setup: err=%v repo=%v fields=%v checks=%v", current.err, current.repo, current.fields, current.checks)
			}
		})
	}
}
