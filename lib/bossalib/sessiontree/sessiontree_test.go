package sessiontree

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type field func(*pb.Session)

func session(id string, with ...field) *pb.Session {
	s := &pb.Session{
		Id: id, Title: "Title " + id, OrganizationId: "org", DaemonId: "mac-1",
		RepoOriginUrl: "https://github.com/acme/web",
	}
	for _, apply := range with {
		apply(s)
	}
	return s
}

func under(parent string) field {
	return func(s *pb.Session) { s.ParentSessionId = &parent }
}

func onTicket(ticket string) field {
	return func(s *pb.Session) { s.ParentTrackerId = &ticket }
}

func asks(s *pb.Session) {
	s.Attention = &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_QUESTION}
}

func merged(s *pb.Session)  { s.State = pb.SessionState_SESSION_STATE_MERGED }
func running(s *pb.Session) { s.HasActiveChat = true }

func archivedCount(n uint32) field {
	return func(s *pb.Session) { s.ParentArchivedMergedCount = n }
}

func ids(sessions []*pb.Session) []string {
	out := []string{}
	for _, s := range sessions {
		out = append(out, s.GetId())
	}
	return out
}

func one(t *testing.T, sessions ...*pb.Session) *Family {
	t.Helper()
	families := Gather(sessions)
	if len(families.All) != 1 {
		t.Fatalf("families = %d, want 1", len(families.All))
	}
	return families.All[0]
}

func TestGatherJoinsATicketAcrossMachinesUnderTheSessionOneNames(t *testing.T) {
	epic := session("epic", func(s *pb.Session) { s.TrackerId = new("ABC-1") })
	family := one(t,
		epic,
		session("done", onTicket("ABC-1"), under("epic"), merged),
		session("asking", onTicket("ABC-1"), under("epic"), asks),
		session("busy", onTicket("ABC-1"), running, func(s *pb.Session) { s.DaemonId = "mac-2" }),
		session("quiet", onTicket("ABC-1"), under("epic")),
		session("lone", running),
	)
	if family.Parent != epic || family.Ticket != "ABC-1" {
		t.Fatalf("parent = %v, ticket = %q", family.Parent.GetId(), family.Ticket)
	}
	if got, want := ids(family.Children), []string{"done", "asking", "busy", "quiet"}; !slices.Equal(got, want) {
		t.Fatalf("children = %v, want %v", got, want)
	}
	if got, want := family.Rollup, (Rollup{Total: 4, Merged: 1, NeedsYou: 1, Working: 1}); got != want {
		t.Fatalf("rollup = %+v, want %+v", got, want)
	}
}

func TestGatherPicksTheOldestNamedParentAndNeverASubSession(t *testing.T) {
	at := func(seconds int64) field {
		return func(s *pb.Session) { s.CreatedAt = &timestamppb.Timestamp{Seconds: seconds} }
	}
	family := one(t,
		session("young", at(20)),
		session("old", at(10)),
		session("a", onTicket("ABC-1"), under("young")),
		session("b", onTicket("ABC-1"), under("old")),
		session("c", onTicket("ABC-1"), under("a"), at(1)),
	)
	if got := family.Parent.GetId(); got != "old" {
		t.Fatalf("parent = %q, want old", got)
	}
}

func TestGatherCountsEachMachinesArchivedSubSessionsOnce(t *testing.T) {
	family := one(t,
		session("epic", archivedCount(3)),
		session("one", under("epic"), archivedCount(2)),
		session("two", under("epic"), archivedCount(2)),
		session("far", under("epic"), archivedCount(1), func(s *pb.Session) { s.DaemonId = "mac-2" }),
	)
	if got, want := family.Rollup, (Rollup{Total: 7, Merged: 4}); got != want {
		t.Fatalf("rollup = %+v, want %+v", got, want)
	}
}

func TestGatherKeepsARollupWhenEverySubSessionIsArchived(t *testing.T) {
	family := one(t, session("o", archivedCount(2)))
	if family.Archived != 2 || family.Rollup.Total != 2 || len(family.Children) != 0 {
		t.Fatalf("family = %+v", family)
	}
}

func TestGatherLeavesASubSessionTopLevelWithoutAListedParent(t *testing.T) {
	gone := session("gone", func(s *pb.Session) { s.ArchivedAt = timestamppb.Now() })
	for name, sessions := range map[string][]*pb.Session{
		"missing":  {session("a", under("missing"))},
		"archived": {gone, session("a", under("gone"))},
	} {
		if families := Gather(sessions); len(families.All) != 0 {
			t.Errorf("%s parent: families = %d, want none", name, len(families.All))
		}
	}
}

func TestGatherNestsOneLevelOnly(t *testing.T) {
	families := Gather([]*pb.Session{
		session("top"), session("child", under("top")), session("grandchild", under("child")),
	})
	if families.ParentOf("grandchild") != nil || families.HeadedBy("child") != nil {
		t.Fatal("a sub-session headed a family")
	}
	if families.ParentOf("child") != families.HeadedBy("top") {
		t.Fatal("child is not under top")
	}
}

func TestGatherKeepsTicketsApartByOrganizationAndIssuesByRepository(t *testing.T) {
	families := Gather([]*pb.Session{
		session("a", onTicket("ABC-1")),
		session("b", onTicket("ABC-1"), func(s *pb.Session) { s.OrganizationId = "other" }),
		session("c", onTicket("GH-1")),
		session("d", onTicket("GH-1"), func(s *pb.Session) { s.RepoOriginUrl = "https://github.com/acme/api" }),
		session("e", onTicket("GH-1"), func(s *pb.Session) { s.RepoOriginUrl = "git@github.com:acme/web.git" }),
	})
	if len(families.All) != 4 {
		t.Fatalf("families = %d, want 4", len(families.All))
	}
}

func TestASnoozedSubSessionNeedsNobody(t *testing.T) {
	family := one(t, session("a", onTicket("ABC-1"), asks, func(s *pb.Session) { s.CallerSnooze = &pb.SessionSnooze{} }))
	if family.Rollup.NeedsYou != 0 {
		t.Fatalf("needs = %d, want 0", family.Rollup.NeedsYou)
	}
}

func TestSummariesCountWhatAFilterLeftOut(t *testing.T) {
	all := []*pb.Session{
		session("epic"), session("a", under("epic"), merged), session("b", under("epic")),
		session("other"), session("c", under("other")),
	}
	got := Summaries(all, all[2:3])
	if len(got) != 1 || got[0].ParentSessionID != "epic" || got[0].Total != 2 || got[0].Merged != 1 {
		t.Fatalf("summaries = %+v", got)
	}
	if !slices.Equal(got[0].SubSessionIDs, []string{"a", "b"}) {
		t.Fatalf("sub-sessions = %v", got[0].SubSessionIDs)
	}
}
