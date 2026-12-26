package newsession

import (
	"context"
	"slices"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestNewSession_LinearTicketOptionShownWithOnlyNamedKeys(t *testing.T) {
	sc := &stubClient{repos: []*pb.Repo{
		{Id: "repo-1", DisplayName: "alpha", LocalPath: "/path/alpha", DefaultBaseBranch: "main", TrackerKeyNames: []string{"ISSUES_LINEAR_API_KEY"}},
	}}
	m := sendMsg(t, NewModel(sc, context.Background()), ReposMsg{Repos: sc.repos})
	if !slices.ContainsFunc(m.buildSessionTypeOptions(), func(opt sessionTypeOption) bool { return opt.typ == sessionTypeLinearTicket }) {
		t.Fatal("no Linear option for a repo whose Linear keys are all named")
	}
}
