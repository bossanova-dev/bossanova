package e2e_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/tuitest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestTUI_BugReportReview_DaemonLifecycle_AC288301(t *testing.T) {
	if testing.Short() {
		t.Skip("slow PTY test; run make test-boss-all")
	}
	requests := make(chan *pb.ReportBugRequest, 1)
	server := httptest.NewServer(connect.NewUnaryHandler(bossanovav1connect.OrchestratorServiceReportBugProcedure,
		func(_ context.Context, req *connect.Request[pb.ReportBugRequest]) (*connect.Response[pb.ReportBugResponse], error) {
			requests <- req.Msg
			return connect.NewResponse(&pb.ReportBugResponse{ReportId: "pty-report"}), nil
		}))
	t.Cleanup(server.Close)
	h := tuitest.New(t, tuitest.WithRepos(testRepos()...), tuitest.WithSessions(testSessions()...),
		tuitest.WithEnv("BOSS_REPORT_URL="+server.URL))
	if err := h.Driver.WaitForText(waitTimeout, "Fix login bug"); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.SendNamedKey("ctrl+g"); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.WaitForText(waitTimeout, "What went wrong?"); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.SendString("PTY report description"); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.SendEnter(); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.WaitForText(waitTimeout, "[x] Client identity"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.Driver.SendNamedKey("down"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Driver.SendKey(' '); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.WaitForText(waitTimeout, "[x] Session summaries"); err != nil {
		t.Fatal(err)
	}
	t.Logf("review screen:\n%s", h.Driver.Screen())
	if err := h.Driver.SendEnter(); err != nil {
		t.Fatal(err)
	}
	if err := h.Driver.WaitForText(waitTimeout, "Report submitted"); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-requests:
		if req.Comment != "PTY report description" || len(req.Context.Sessions) == 0 || req.Context.CurrentSession != nil || len(req.Context.DaemonStatuses) > 0 || req.Context.BossLogTail != "" || req.Context.BossdLogTail != "" {
			t.Fatalf("unexpected selected report payload: %v", req)
		}
	default:
		t.Fatal("no report reached the test endpoint")
	}
}
