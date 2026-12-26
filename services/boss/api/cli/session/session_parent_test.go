package session

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func TestNewSendsTheParentTicketAndCreatorSession_Sessions_AC306308(t *testing.T) {
	for _, tc := range []struct{ name, env, ticket string }{
		{"from inside a session", "session-orchestrator", "ABC-1"},
		{"from a plain shell", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &verifyOnlyCreateClient{}
			g := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{Getenv: func(name string) string {
				if name == "BOSS_SESSION_ID" {
					return tc.env
				}
				return ""
			}})
			cmd := g.NewCmd()
			cmd.SetOut(&bytes.Buffer{})
			args := []string{"--repo", "repo-1", "--prompt", "build"}
			if tc.ticket != "" {
				args = append(args, "--parent-ticket", tc.ticket)
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if got := c.request.GetCreatorSessionId(); got != tc.env || (c.request.CreatorSessionId != nil) != (tc.env != "") {
				t.Errorf("creator_session_id = %v, want %q and absent when empty", c.request.CreatorSessionId, tc.env)
			}
			if got := c.request.GetEpicTrackerId(); got != tc.ticket || (c.request.EpicTrackerId != nil) != (tc.ticket != "") {
				t.Errorf("epic_tracker_id = %v, want %q and absent when empty", c.request.EpicTrackerId, tc.ticket)
			}
		})
	}
}

type setParentClient struct {
	Client
	request *pb.UpdateSessionRequest
}

func (c *setParentClient) UpdateSession(_ context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
	c.request = req
	return &pb.Session{Id: req.GetId()}, nil
}

func (c *setParentClient) ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error) {
	return nil, nil
}

func TestSessionSetParent_Sessions_AC306309(t *testing.T) {
	const id = "abcdef0123456789abcdef0123456789"
	run := func(c *setParentClient, ticket string) error {
		cmd := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{}).SessionCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetArgs([]string{"set-parent", id, ticket})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		return cmd.Execute()
	}

	c := &setParentClient{}
	if err := run(c, "abc-1"); err != nil {
		t.Fatal(err)
	}
	if c.request.GetId() != id || c.request.GetEpicTrackerId() != "ABC-1" {
		t.Errorf("request = %v, want session %s under ABC-1", c.request, id)
	}

	c = &setParentClient{}
	if err := run(c, "the epic's title"); err == nil || c.request != nil {
		t.Errorf("error = %v, request = %v; want a refusal before any write", err, c.request)
	}
}

func TestParentColumnAndShowLine_Sessions_AC306308(t *testing.T) {
	ticket, parent := "ABC-1", "session-parent"
	underBoth := &pb.Session{ParentTrackerId: &ticket, ParentSessionId: &parent}
	underTicket := &pb.Session{ParentTrackerId: &ticket}
	underSession := &pb.Session{ParentSessionId: &parent}
	top := &pb.Session{}

	cols, rows := withParentColumn([]table.Column{{Title: "ID"}}, []table.Row{{"a"}}, []*pb.Session{top})
	if len(cols) != 1 || len(rows[0]) != 1 {
		t.Errorf("an unnested list grew a column: %v %v", cols, rows)
	}
	cols, rows = withParentColumn([]table.Column{{Title: "ID"}}, []table.Row{{"a"}, {"b"}, {"c"}},
		[]*pb.Session{underBoth, underSession, top})
	if len(cols) != 2 || cols[1].Title != "PARENT" {
		t.Fatalf("columns = %v, want a PARENT column", cols)
	}
	for i, want := range []string{ticket, parent, ""} {
		if rows[i][1] != want {
			t.Errorf("row %d parent = %q, want %q", i, rows[i][1], want)
		}
	}

	for _, tc := range []struct {
		sess *pb.Session
		want string
	}{
		{underBoth, "ABC-1 (session session-parent)"},
		{underTicket, "ABC-1 (no session)"},
		{underSession, "session session-parent"},
		{top, ""},
	} {
		out := captureStdout(t, func() { printSessionShowHeader(tc.sess) })
		if got := sessionShowParentLabel(tc.sess); got != tc.want {
			t.Errorf("label = %q, want %q", got, tc.want)
		}
		if strings.Contains(out, "Parent:") != (tc.want != "") || !strings.Contains(out, tc.want) {
			t.Errorf("show output for %q:\n%s", tc.want, out)
		}
	}
}
