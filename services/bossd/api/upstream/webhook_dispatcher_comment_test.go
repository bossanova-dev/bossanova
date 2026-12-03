package upstream

import (
	"context"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"
)

// commentAwareRefresher records which refresh each delivery reached.
type commentAwareRefresher struct {
	fakePRRefresher
	commentCalls []refreshCall
}

func (f *commentAwareRefresher) RefreshPRComments(_ context.Context, repoOriginURL string, prNumber int) error {
	f.commentCalls = append(f.commentCalls, refreshCall{repoOriginURL: repoOriginURL, prNumber: prNumber})
	return nil
}

// A PR conversation comment reaches the comment refresh, so verify's
// page-bearing comment is read at once; any other delivery refreshes as before.
func TestDispatch_ACommentDeliveryRefreshesAsAComment(t *testing.T) {
	for _, tc := range []struct {
		eventType   string
		wantComment bool
	}{
		{"issue_comment", true},
		{"pull_request", false},
		{"check_run", false},
	} {
		t.Run(tc.eventType, func(t *testing.T) {
			refresher := &commentAwareRefresher{}
			ev := &pb.WebhookEvent{EventType: tc.eventType, RepoOriginUrl: "https://github.com/acme/widgets", PullRequest: 4842}
			if err := NewWebhookDispatcher(refresher, zerolog.Nop()).Dispatch(context.Background(), ev); err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			want := refreshCall{repoOriginURL: ev.RepoOriginUrl, prNumber: 4842}
			comment, plain := refresher.commentCalls, refresher.calls
			if !tc.wantComment {
				comment, plain = plain, comment
			}
			if len(comment) != 1 || comment[0] != want || len(plain) != 0 {
				t.Fatalf("comment refreshes = %v, plain refreshes = %v; want the %s delivery to reach only its own refresh", refresher.commentCalls, refresher.calls, tc.eventType)
			}
		})
	}
}
