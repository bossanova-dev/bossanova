package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

type markReadyProvider struct {
	mergeGateProvider
	origin string
	marked []int
	err    error
}

func (p *markReadyProvider) MarkReadyForReview(_ context.Context, origin string, pr int) error {
	p.origin, p.marked = origin, append(p.marked, pr)
	return p.err
}

func TestMarkDraftReadyMarksTheSessionsOwnPR_Sessions_AC568004(t *testing.T) {
	pr := 7
	for _, tc := range []struct {
		name    string
		id      string
		store   lifecycleSessionStoreFake
		refuses error
		want    connect.Code
		marks   int
	}{
		{name: "a draft", id: "s1", store: lifecycleSessionStoreFake{session: &models.Session{ID: "s1", RepoID: "r1", PRNumber: &pr}}, marks: 1},
		{name: "GitHub refuses", id: "s1", store: lifecycleSessionStoreFake{session: &models.Session{ID: "s1", RepoID: "r1", PRNumber: &pr}}, refuses: errors.New("rate limited"), want: connect.CodeUnavailable, marks: 1},
		{name: "no pull request", id: "s1", store: lifecycleSessionStoreFake{session: &models.Session{ID: "s1", RepoID: "r1"}}, want: connect.CodeFailedPrecondition},
		{name: "no such session", id: "s1", store: lifecycleSessionStoreFake{getErr: domain.ErrNotFound}, want: connect.CodeNotFound},
		{name: "no id", id: " ", want: connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &markReadyProvider{err: tc.refuses}
			srv := &Server{
				sessions: &tc.store,
				repos:    &archiveRepoStoreFake{repo: &models.Repo{ID: "r1", OriginURL: "https://github.com/acme/repo"}},
				provider: provider,
				logger:   zerolog.Nop(),
			}
			_, err := srv.MarkDraftReady(context.Background(), connect.NewRequest(&pb.MarkDraftReadyRequest{SessionId: tc.id}))
			if (err == nil) != (tc.want == 0) || err != nil && connect.CodeOf(err) != tc.want {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(provider.marked) != tc.marks || tc.marks == 1 && (provider.marked[0] != 7 || provider.origin != "https://github.com/acme/repo") {
				t.Fatalf("marked %v on %q", provider.marked, provider.origin)
			}
		})
	}
}
