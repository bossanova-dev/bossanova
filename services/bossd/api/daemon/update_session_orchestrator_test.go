package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd/internal/db"
)

func TestUpdateSession_OrchestratorDesignation(t *testing.T) {
	ctx := context.Background()
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)
	repo, err := repos.Create(ctx, db.CreateRepoParams{DisplayName: "r", LocalPath: "/tmp/r", OriginURL: "https://github.com/acme/r", DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/wt"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := sessions.Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "t", BranchName: "b", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	var emitted *pb.Session
	srv := &Server{sessions: sessions, repos: repos, onSessionUpdated: func(_ context.Context, p *pb.Session) { emitted = p }}

	title := "renamed"
	for _, step := range []struct {
		name string
		req  *pb.UpdateSessionRequest
		want bool
	}{
		{"designate", &pb.UpdateSessionRequest{Id: sess.ID, IsOrchestrator: new(true)}, true},
		{"rename keeps it", &pb.UpdateSessionRequest{Id: sess.ID, Title: &title}, true},
		{"remove", &pb.UpdateSessionRequest{Id: sess.ID, IsOrchestrator: new(false)}, false},
	} {
		emitted = nil
		resp, err := srv.UpdateSession(ctx, connect.NewRequest(step.req))
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		stored, err := sessions.Get(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Msg.GetSession().GetIsOrchestrator() != step.want || emitted.GetIsOrchestrator() != step.want || stored.IsOrchestrator != step.want {
			t.Fatalf("%s: response=%v emitted=%v stored=%v, want %v", step.name, resp.Msg.GetSession().GetIsOrchestrator(), emitted.GetIsOrchestrator(), stored.IsOrchestrator, step.want)
		}
	}
}
