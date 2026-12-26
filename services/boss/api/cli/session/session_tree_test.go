package session

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func treeFixture() []*pb.Session {
	epic, ticket := "epic", "ABC-9"
	return []*pb.Session{
		{Id: "one", Title: "Alone"},
		{Id: "child", Title: "First part", ParentSessionId: &epic},
		{Id: "epic", Title: "Whole thing"},
		{Id: "ticketed", Title: "Ticket part", ParentTrackerId: &ticket},
		{Id: "merged", Title: "Done part", ParentSessionId: &epic, State: pb.SessionState_SESSION_STATE_MERGED},
	}
}

type treeListStub struct {
	Client
	sessions []*pb.Session
}

func (s *treeListStub) ListSessions(_ context.Context, req *pb.ListSessionsRequest, _ rpc.SessionReadOptions) ([]*pb.Session, error) {
	var out []*pb.Session
	for _, sess := range s.sessions {
		if len(req.GetStates()) == 0 || slices.Contains(req.GetStates(), sess.GetState()) {
			out = append(out, sess)
		}
	}
	return out, nil
}

func treeGroup() *Group {
	stub := &treeListStub{sessions: treeFixture()}
	return New(func(*cobra.Command) (Client, error) { return stub, nil }, Options{})
}

func TestSessionTreePutsSubSessionsUnderTheirParent(t *testing.T) {
	sessions := treeFixture()
	tree := newSessionTree(sessions, sessions)
	var got []string
	for _, row := range tree {
		id := "-"
		if row.sess != nil {
			id = row.sess.GetId()
		}
		if row.nested {
			id = "  " + id
		}
		got = append(got, id)
	}
	if want := "one|epic|  child|  merged|-|  ticketed"; strings.Join(got, "|") != want {
		t.Fatalf("rows = %q, want %q", strings.Join(got, "|"), want)
	}
}

func TestSessionTreeCountsWhatAStateFilterLeftOut(t *testing.T) {
	all := treeFixture()
	tree := newSessionTree(all, all[1:2])
	if len(tree) != 2 || tree[0].sess != nil || !tree[1].nested {
		t.Fatalf("rows = %+v", tree)
	}
	if got := tree[0].family.Rollup; got.Total != 2 || got.Merged != 1 {
		t.Fatalf("rollup = %+v", got)
	}
}

func TestSessionListTreeJSONReportsParents_Sessions_AC306329(t *testing.T) {
	out, err := executeSessionList(treeGroup(), "--tree", "--json", "--state", "merged")
	if err != nil {
		t.Fatalf("ls --tree --json: %v\n%s", err, out)
	}
	var got sessionListJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if len(got.Sessions) != 1 || len(got.Parents) != 1 || got.Parents[0].Total != 2 || got.Parents[0].Merged != 1 {
		t.Fatalf("sessions = %d, parents = %+v", len(got.Sessions), got.Parents)
	}
}

func TestSessionListTreeTableKeepsEveryListedSession(t *testing.T) {
	out, err := executeSessionList(treeGroup(), "--tree")
	if err != nil {
		t.Fatalf("ls --tree: %v\n%s", err, out)
	}
	for _, sess := range treeFixture() {
		if !strings.Contains(out, sess.GetTitle()) {
			t.Fatalf("%q missing from\n%s", sess.GetTitle(), out)
		}
	}
}
