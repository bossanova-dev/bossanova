package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
)

// TestUpdateRepoMark_Sessions_AC306314: each half of a mark is stored by name,
// "" returns it to the default, a name this daemon does not know is kept for
// the client that does, a colour value is refused, and the change reaches the
// repo's sessions.
func TestUpdateRepoMark_Sessions_AC306314(t *testing.T) {
	ctx := context.Background()
	database := dbtest.New(t)
	repos := db.NewRepoStore(database)
	sessions := db.NewSessionStore(database)
	repo, err := repos.Create(ctx, db.CreateRepoParams{DisplayName: "web", LocalPath: "/tmp/web", OriginURL: "https://github.com/acme/web.git", DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/wt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "one", WorktreePath: "/tmp/wt/one", BranchName: "one", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	var published []*pb.Session
	s := New(Config{
		Repos:            repos,
		Sessions:         sessions,
		Logger:           zerolog.Nop(),
		OnSessionUpdated: func(_ context.Context, p *pb.Session) { published = append(published, p) },
	})

	for _, tc := range []struct {
		name                string
		color, icon         *string
		wantColor, wantIcon string
		refused             bool
	}{
		{name: "set both", color: new("pink"), icon: new("key"), wantColor: "pink", wantIcon: "key"},
		{name: "change one half", icon: new("tag"), wantColor: "pink", wantIcon: "tag"},
		{name: "unknown names are kept", color: new("chartreuse"), icon: new("rocket-ship"), wantColor: "chartreuse", wantIcon: "rocket-ship"},
		{name: "hex is refused", color: new("#ff0000"), wantColor: "chartreuse", wantIcon: "rocket-ship", refused: true},
		{name: "empty returns to the default", color: new(""), icon: new("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			published = nil
			resp, err := s.UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: repo.ID, MarkColor: tc.color, MarkIcon: tc.icon}))
			if tc.refused {
				if connect.CodeOf(err) != connect.CodeInvalidArgument {
					t.Fatalf("error = %v, want INVALID_ARGUMENT", err)
				}
				if len(published) != 0 {
					t.Fatal("a refused update published sessions")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got := resp.Msg.GetRepo(); got.GetMarkColor() != tc.wantColor || got.GetMarkIcon() != tc.wantIcon {
					t.Fatalf("response mark = %q/%q, want %q/%q", got.GetMarkColor(), got.GetMarkIcon(), tc.wantColor, tc.wantIcon)
				}
				if len(published) != 1 || published[0].GetRepoMarkColor() != tc.wantColor || published[0].GetRepoMarkIcon() != tc.wantIcon {
					t.Fatalf("published = %v, want one session with mark %q/%q", published, tc.wantColor, tc.wantIcon)
				}
			}
			stored, err := repos.Get(ctx, repo.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.MarkColor != tc.wantColor || stored.MarkIcon != tc.wantIcon {
				t.Fatalf("stored mark = %q/%q, want %q/%q", stored.MarkColor, stored.MarkIcon, tc.wantColor, tc.wantIcon)
			}
		})
	}
}
