package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/apiversion"
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/evidence"
	"github.com/recurser/bossd/internal/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSessionAttention_MatchesGetSessionVerifyPark(t *testing.T) {
	for _, code := range []string{"human-review:security", "ledger-open"} {
		t.Run(code, func(t *testing.T) {
			n := 1
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, UpdatedAt: time.Now()}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: code, HeadSHA: timelineHead})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
			s.sessions = &sessionStoreFake{sess: row}
			served, err := s.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: row.ID}))
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.SessionAttention(t.Context(), row.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := served.Msg.Session.Attention
			if got == nil || got.GetKind() != want.GetKind() || !slices.Equal(got.GetParkCodes(), want.GetParkCodes()) || len(got.GetParkCodes()) == 0 {
				t.Fatalf("attention = %v, want served verify park %v", got, want)
			}
		})
	}
}

func TestSessionAttention_UnknownSession(t *testing.T) {
	s := &Server{sessions: &sessionStoreFake{}}
	got, err := s.SessionAttention(t.Context(), "missing")
	if got != nil || connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("attention = %v, error = %v; want nil, NotFound", got, err)
	}
}

func TestAttentionProofDigest_CurrentHeadAcrossReadSurfaces(t *testing.T) {
	digest := "sha256:" + strings.Repeat("c", 64)
	for _, state := range []struct {
		name   string
		status vcs.DisplayStatus
		kind   pb.AttentionKind
	}{
		{"review", vcs.DisplayStatusNeedsHuman, pb.AttentionKind_ATTENTION_KIND_REVIEW},
		{"merge", vcs.DisplayStatusPassing, pb.AttentionKind_ATTENTION_KIND_MERGE},
		{"fix", vcs.DisplayStatusFailing, pb.AttentionKind_ATTENTION_KIND_FIX},
		{"in progress", vcs.DisplayStatusChecking, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
	} {
		for _, proof := range []struct {
			name   string
			record *evidence.ProofRecord
			want   string
		}{
			{"current", &evidence.ProofRecord{Head: strings.ToUpper(timelineHead), Digest: digest}, digest},
			{"older head", &evidence.ProofRecord{Head: strings.Repeat("b", 40), Digest: digest}, ""},
			{"legacy", &evidence.ProofRecord{Head: timelineHead, Digest: digest, Legacy: true}, ""},
			{"no digest", &evidence.ProofRecord{Head: timelineHead}, ""},
			{"no record", nil, ""},
		} {
			t.Run(state.name+"/"+proof.name, func(t *testing.T) {
				n := 1
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n}
				if state.kind == pb.AttentionKind_ATTENTION_KIND_FIX {
					row.State = machine.Blocked
				}
				tracker := status.NewDisplayTracker()
				info := vcs.DisplayInfo{Status: state.status, VerifyReason: "human-review:database", HeadSHA: timelineHead, HasFailures: state.status == vcs.DisplayStatusFailing}
				if state.status == vcs.DisplayStatusPassing {
					mergeable := true
					info.Mergeable = &mergeable
				}
				tracker.Set(row.ID, info)
				s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
				if state.kind == pb.AttentionKind_ATTENTION_KIND_MERGE {
					s.checkSnapshots = &fakeCheckSnapshotStore{snaps: []db.CheckSnapshot{{HeadSHA: timelineHead, RawJSON: checksJSON(t, greenCI(2, ""))}}}
				}
				s.evidence = stubEvidence{}
				if proof.record != nil {
					s.evidence = attentionProofEvidence{record: *proof.record}
				}
				listed, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				s.sessions = &sessionStoreFake{sess: row}
				fetched, err := s.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: row.ID}))
				if err != nil {
					t.Fatal(err)
				}
				streamed := &pb.Session{Id: row.ID, PrProofDigest: "stale"}
				s.HydrateAttentionForStream(t.Context(), streamed)
				for _, got := range []*pb.Session{onlySession(t, listed.Msg.Sessions), fetched.Msg.Session, streamed} {
					if got.GetAttention().GetKind() != state.kind || got.GetPrProofDigest() != proof.want {
						t.Fatalf("attention=%v digest=%q; want kind=%v digest=%q", got.GetAttention(), got.GetPrProofDigest(), state.kind, proof.want)
					}
				}
			})
		}
	}
}

type latestProofEvidence struct {
	attentionProofEvidence
	latest *evidence.ProofRecord
}

func (e latestProofEvidence) LatestProof(string) (evidence.ProofRecord, bool) {
	if e.latest == nil {
		return evidence.ProofRecord{}, false
	}
	return *e.latest, true
}

// A parked PR whose chat the operator starts reads in progress, so its
// attention drops the park's proof page; the session still serves the PR's
// newest proof page, and the head it was made for, on every read surface.
// A record without a page serves its proof note's block in its place.
func TestAttentionProofURL_ServedWhileAChatWorks_Sessions_AC255701(t *testing.T) {
	page, older := "https://proof.example/12", strings.Repeat("b", 40)
	digest := "sha256:" + strings.Repeat("c", 64)
	summary := "## Verify\n\n- **AC1** proven"
	for _, tc := range []struct {
		name                           string
		latest                         *evidence.ProofRecord
		wantURL, wantHead, wantSummary string
	}{
		{"current head", &evidence.ProofRecord{Head: timelineHead, Page: page, Digest: digest}, page, timelineHead, ""},
		{"older head", &evidence.ProofRecord{Head: older, Page: page, Digest: digest}, page, older, ""},
		{"page with a summary", &evidence.ProofRecord{Head: timelineHead, Page: page, Digest: digest, Summary: summary}, page, timelineHead, ""},
		{"summary without a page", &evidence.ProofRecord{Head: older, Digest: digest, Summary: summary}, "", older, summary},
		{"summary and why there is no page", &evidence.ProofRecord{Head: older, Digest: digest, Summary: summary, PageProblem: evidence.PageProblem{Reason: "upload-failed", Detail: "hosted proof pages are not configured"}}, "", older, summary},
		{"no page", &evidence.ProofRecord{Head: timelineHead, Digest: digest}, "", "", ""},
		{"no record", nil, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 12
			chatID := "chat"
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, UpdatedAt: time.Now()}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: "human-review:security", HeadSHA: timelineHead})
			chats := map[string][]*domain.AgentChat{row.ID: {{SessionID: row.ID, AgentSessionID: chatID}}}
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, chats, tracker, status.NewTracker())
			s.chatStatus.Update(chatID, pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
			s.evidence = latestProofEvidence{attentionProofEvidence: attentionProofEvidence{record: evidence.ProofRecord{Head: timelineHead, Page: page, Digest: digest}}, latest: tc.latest}
			listed, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			s.sessions = &sessionStoreFake{sess: row}
			fetched, err := s.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: row.ID}))
			if err != nil {
				t.Fatal(err)
			}
			streamed := &pb.Session{Id: row.ID, PrProofUrl: "stale", PrProofHeadSha: "stale", PrProofSummary: "stale", PrProofPageProblem: &pb.ProofPageProblem{Reason: "stale"}}
			s.HydrateAttentionForStream(t.Context(), streamed)
			for _, got := range []*pb.Session{onlySession(t, listed.Msg.Sessions), fetched.Msg.Session, streamed} {
				if kind := got.GetAttention().GetKind(); kind != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS || got.GetAttention().GetProofUrl() != "" {
					t.Fatalf("attention = %v; want in progress with no park proof page", got.GetAttention())
				}
				if got.GetPrProofUrl() != tc.wantURL || got.GetPrProofHeadSha() != tc.wantHead || got.GetPrProofSummary() != tc.wantSummary {
					t.Fatalf("pr_proof_url=%q pr_proof_head_sha=%q pr_proof_summary=%q; want %q, %q, %q", got.GetPrProofUrl(), got.GetPrProofHeadSha(), got.GetPrProofSummary(), tc.wantURL, tc.wantHead, tc.wantSummary)
				}
				var want evidence.PageProblem
				if tc.wantSummary != "" {
					want = tc.latest.PageProblem
				}
				if problem := got.GetPrProofPageProblem(); problem.GetReason() != want.Reason || problem.GetDetail() != want.Detail || (want == evidence.PageProblem{}) != (problem == nil) {
					t.Fatalf("pr_proof_page_problem = %v; want %+v", problem, want)
				}
			}
		})
	}
}

// TestAttentionListParkCases serves a sign-off park as a REVIEW whose merge
// records the approval and a blocked park as a FIX that never offers a merge,
// with the open checklist items its park note recorded.
func TestAttentionListParkCases(t *testing.T) {
	review, fix := pb.AttentionKind_ATTENTION_KIND_REVIEW, pb.AttentionKind_ATTENTION_KIND_FIX
	for _, tc := range []struct {
		id, code, label, sentence string
		kind                      pb.AttentionKind
		openItems                 []string
	}{
		{"2979", "human-review:ui", "", "Not verified · waiting for you · a UI change · evidence video (2:40)", review, nil},
		{"2983", "human-review:security", "outbound requests", "Not verified · waiting for you · this PR changes outbound requests · evidence video (2:40)", review, nil},
		{"2987", "human-review:database", "", "Not verified · waiting for you · a database migration for a person to review · evidence video (2:40)", review, nil},
		{"3189", "human-review:unproven", "", "Not verified · waiting for you · some checks have no evidence that they pass · evidence video (2:40)", review, nil},
		{"no-receipt", "no-receipt", "", "Not verified · waiting for you · the latest commit has not had an automated build and review, or changed after its review · evidence video (2:40)", review, nil},
		{"mixed", "human-review:ui,ledger-open", "", "Not verified · blocked · the PR checklist has 1 open item · evidence video (2:40)", fix, []string{"Open human follow-up: watch the rollout"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			n := 1
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, UpdatedAt: time.Now()}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: tc.code, VerifyLabel: tc.label, HeadSHA: timelineHead})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
			s.evidence = openItemsEvidence{
				stubEvidence: stubEvidence{"s": evidence.Entry{Summary: evidence.Summary{Head: timelineHead, VideoURL: "https://proof.example/video.mp4", VideoDuration: 160 * time.Second, Proven: 3, Total: 4}}},
				head:         timelineHead,
				items:        []string{"Open human follow-up: watch the rollout"},
			}
			resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			got := onlySession(t, resp.Msg.Sessions).GetAttention()
			if got.GetKind() != tc.kind || got.GetSentence() != tc.sentence {
				t.Fatalf("attention = %v", got)
			}
			if merges := slices.Contains(got.GetActions(), pb.AttentionAction_ATTENTION_ACTION_MERGE); merges != (tc.kind == review) {
				t.Fatalf("actions = %v; MERGE offered = %v on a %v", got.GetActions(), merges, tc.kind)
			}
			if !slices.Equal(got.GetOpenItems(), tc.openItems) {
				t.Fatalf("open items = %q, want %q", got.GetOpenItems(), tc.openItems)
			}
		})
	}
}

// openItemsEvidence serves items as the park note's open items on head.
type openItemsEvidence struct {
	stubEvidence
	head  string
	items []string
	asks  []string
}

func (e openItemsEvidence) ParkAsks(_, head string) []string {
	if head != e.head {
		return nil
	}
	return e.asks
}

func TestAttentionHydratesFullParkAsks(t *testing.T) {
	n := 1
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, UpdatedAt: time.Now()}
	tracker := status.NewDisplayTracker()
	tracker.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: "human-review:ui", VerifyLabel: "low: UI, Shared record, Clearing stored refer…", HeadSHA: timelineHead})
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
	asks := []string{"UI", "Shared record", "Clearing stored referrer details", "Fourth area"}
	s.evidence = openItemsEvidence{head: timelineHead, asks: asks}
	resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := onlySession(t, resp.Msg.Sessions).GetAttention().GetAsks(); !slices.Equal(got, asks) {
		t.Fatalf("asks = %q, want %q", got, asks)
	}
}

func (e openItemsEvidence) OpenItems(_, head string) []string {
	if head != e.head {
		return nil
	}
	return e.items
}

type attentionCronStore struct {
	db.CronJobStore
	jobs  []*domain.CronJob
	reads int
}

func (f *attentionCronStore) ListByRepo(context.Context, string) ([]*domain.CronJob, error) {
	f.reads++
	return f.jobs, nil
}

type attentionSessionStore struct {
	db.SessionStore
	row *models.Session
}

func (f *attentionSessionStore) Get(context.Context, string) (*models.Session, error) {
	return f.row, nil
}

type attentionResumeStore struct {
	db.ResumeAttemptStore
	rows []*domain.ResumeAttempt
	key  string
}

func (f *attentionResumeStore) ListByBudget(_ context.Context, _, key string) ([]*domain.ResumeAttempt, error) {
	f.key = key
	return f.rows, nil
}

// TestAttentionFactoryMerge reads the repo's verify jobs from its cron jobs,
// once a minute per repo, and answers a green, mergeable PR nothing verified
// by them: in progress with unknown admission when a verify job is enabled,
// and otherwise an unverified MERGE, a disabled verify job included.
// A job counts as verify by its prompt or by running the boss-verify cron gate.
func TestAttentionFactoryMerge(t *testing.T) {
	const verifyGate = `node "$HOME/.claude/skills/boss-verify/toolbox/cron-gates/boss-verify.mjs"`
	for _, tc := range []struct {
		name string
		jobs []*domain.CronJob
		kind pb.AttentionKind
	}{
		{"absent", nil, pb.AttentionKind_ATTENTION_KIND_MERGE},
		{"unrelated", []*domain.CronJob{{Prompt: "/boss-build", IsEnabled: true}}, pb.AttentionKind_ATTENTION_KIND_MERGE},
		{"disabled", []*domain.CronJob{{Prompt: "/boss-verify", IsEnabled: false}}, pb.AttentionKind_ATTENTION_KIND_MERGE},
		{"disabled gate", []*domain.CronJob{{Prompt: "/gi-verify", GateCommand: verifyGate, IsEnabled: false}}, pb.AttentionKind_ATTENTION_KIND_MERGE},
		{"enabled", []*domain.CronJob{{Prompt: "$boss-verify headless", IsEnabled: true}}, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		{"enabled gate", []*domain.CronJob{{Prompt: "/gi-verify", GateCommand: verifyGate, IsEnabled: true}}, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		{"one of two enabled", []*domain.CronJob{{Prompt: "/boss-verify", IsEnabled: false}, {Prompt: "/boss-verify", IsEnabled: true}}, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 1
			mergeable := true
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", PRNumber: &n, State: machine.ReadyForReview}
			tr := status.NewDisplayTracker()
			tr.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusPassing, HeadSHA: timelineHead, Mergeable: &mergeable})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tr, nil)
			crons := &attentionCronStore{jobs: tc.jobs}
			s.cronJobs = crons
			s.checkSnapshots = &fakeCheckSnapshotStore{snaps: []db.CheckSnapshot{{HeadSHA: timelineHead, RawJSON: checksJSON(t, greenCI(2, ""))}}}
			// Use ordinary checks only: the fixture's pending verify status is not CI.
			for range 2 {
				resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				got := onlySession(t, resp.Msg.Sessions).GetAttention()
				if got.GetKind() != tc.kind {
					t.Fatalf("attention = %v, want %v", got, tc.kind)
				}
				if tc.kind == pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS && got.GetProgressLabel() != attention.VerifyUnknownLabel {
					t.Fatalf("progress label = %q, want verify unknown", got.GetProgressLabel())
				}
				if tc.kind != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS && !got.GetIsUnverified() {
					t.Fatalf("merge-ready attention %v is not marked unverified", got)
				}
			}
			if crons.reads != 1 {
				t.Fatalf("cron reads=%d, want 1 (cached)", crons.reads)
			}
		})
	}
}

// TestAttentionVerifiedMerge reads "verified" from the persisted check
// snapshot of the current head: a successful boss/verify status there serves a
// verified MERGE, and no verdict there serves the same MERGE marked
// is_unverified. A snapshot of an older head is not read at all, so its
// verdict never makes the current head merge-ready.
func TestAttentionVerifiedMerge(t *testing.T) {
	const oldHead = "1111111111111111111111111111111111111111"
	success := vcs.CheckConclusionSuccess
	verified := append(greenCI(2, ""), vcs.CheckResult{Name: vcs.VerifyStatusContext, Status: vcs.CheckStatusCompleted, Conclusion: &success, Description: "verified"})
	mergeActions := []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_MERGE, pb.AttentionAction_ATTENTION_ACTION_GITHUB}
	for _, tc := range []struct {
		name       string
		snaps      []db.CheckSnapshot
		kind       pb.AttentionKind
		sentence   string
		actions    []pb.AttentionAction
		unverified bool
	}{
		{
			name:     "verified head",
			snaps:    []db.CheckSnapshot{{HeadSHA: timelineHead, RawJSON: checksJSON(t, verified)}},
			kind:     pb.AttentionKind_ATTENTION_KIND_MERGE,
			sentence: "3 checks passed, ready to merge",
			actions:  mergeActions,
		},
		{
			name:       "no verdict on the head",
			snaps:      []db.CheckSnapshot{{HeadSHA: timelineHead, RawJSON: checksJSON(t, greenCI(2, ""))}},
			kind:       pb.AttentionKind_ATTENTION_KIND_MERGE,
			sentence:   "2 checks passed, not verified",
			actions:    mergeActions,
			unverified: true,
		},
		{
			name:  "verdict on an older head",
			snaps: []db.CheckSnapshot{{HeadSHA: oldHead, RawJSON: checksJSON(t, verified)}},
			kind:  pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 1
			mergeable := true
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", PRNumber: &n, State: machine.ReadyForReview}
			tr := status.NewDisplayTracker()
			tr.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusPassing, HeadSHA: timelineHead, Mergeable: &mergeable})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tr, nil)
			s.checkSnapshots = &fakeCheckSnapshotStore{snaps: tc.snaps}
			resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			got := onlySession(t, resp.Msg.Sessions).GetAttention()
			if got.GetKind() != tc.kind || got.GetSentence() != tc.sentence || !slices.Equal(got.GetActions(), tc.actions) {
				t.Fatalf("attention = %v, want %v %q %v", got, tc.kind, tc.sentence, tc.actions)
			}
			if got.GetIsUnverified() != tc.unverified {
				t.Fatalf("is_unverified = %v, want %v", got.GetIsUnverified(), tc.unverified)
			}
			if len(got.GetParkCodes()) != 0 {
				t.Fatalf("park codes = %v, want none", got.GetParkCodes())
			}
		})
	}
}

func TestAttentionQuestionCache(t *testing.T) {
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r"}
	chat := &domain.AgentChat{ID: "c", SessionID: "s", AgentSessionID: "a", AgentName: "claude"}
	tracker := status.NewTracker()
	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_QUESTION, at(10))
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, map[string][]*domain.AgentChat{"s": {chat}}, nil, tracker)
	s.sessions = &attentionSessionStore{row: row}
	client := &transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "Which option?"}}
	s.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": client})
	// Transcript resolution uses the chat row, just as the actual RPC does.
	s.agentChats = &chatStoreFake{chat: chat}
	for range 2 {
		p := SessionToProto(row)
		s.hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: []*domain.AgentChat{chat}})
		if got := p.GetAttention(); got.GetKind() != pb.AttentionKind_ATTENTION_KIND_QUESTION || got.GetSentence() != "“Which option?”" || got.GetTargetChatId() != "a" {
			t.Fatalf("attention=%v", got)
		}
	}
	if client.calls != 1 {
		t.Fatalf("reads=%d", client.calls)
	}
	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_WORKING, at(11))
	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_QUESTION, at(12))
	client.resp.FinalAssistantText = "A new question?"
	p := SessionToProto(row)
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: []*domain.AgentChat{chat}})
	if p.GetAttention().GetSentence() != "“A new question?”" || client.calls != 2 {
		t.Fatalf("new question=%v reads=%d", p.Attention, client.calls)
	}
}

func TestAttentionResumeDismissalAndRecovery(t *testing.T) {
	chatID := "run-a"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", AgentSessionID: &chatID, State: machine.Blocked}
	ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{{AttemptedAt: at(10), FailureClass: "auth_expired"}, {AttemptedAt: at(12), FailureClass: "auth_expired"}}}
	s := &Server{resumeAttempts: ledger}
	p := SessionToProto(row)
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row})
	if p.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX || !strings.Contains(p.GetAttention().GetSentence(), "same 401") || ledger.key != chatID {
		t.Fatalf("attention=%v key=%s", p.Attention, ledger.key)
	}
	row.DismissedAlertKey = "resume:auth_expired"
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row})
	if p.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX {
		t.Fatal("dismissed alert still visible")
	}
	row.DismissedAlertKey = ""
	row.State = machine.ImplementingPlan
	p.LastAgentActivityAt = timestamppb.New(at(15))
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row})
	if p.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX {
		t.Fatal("recovered run still needs fix")
	}
}

func TestAttention2986NoStaleAlert(t *testing.T) {
	n := 2986
	reason := "old repair failed"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ReadyForReview, PRNumber: &n, BlockedReason: &reason, LastRepairAttemptCount: 5, LastRepairHeadSHA: "old", LastRepairStartedAt: timePtr(at(10))}
	tracker := status.NewDisplayTracker()
	tracker.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, HeadSHA: timelineHead, VerifyReason: "human-review:security"})
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
	chatID := "productive"
	chats := map[string][]*domain.AgentChat{"s": {{SessionID: "s", AgentSessionID: chatID}}}
	s.agentChats = &listSessionsAgentChatStoreFake{chats: chats}
	s.chatStatus = status.NewTracker()
	s.chatStatus.Update(chatID, pb.ChatStatus_CHAT_STATUS_WORKING, at(20))
	s.rotationEvents = fakeRotationEventStore{events: []db.RotationEvent{{SessionID: "s", CreatedAt: at(16), Trigger: pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String(), Outcome: pb.RotationOutcome_ROTATION_OUTCOME_RESPAWN_CAP_EXHAUSTED.String()}}}
	oldHead := "old"
	row.LastAttemptHeadSHA = &oldHead
	row.AgentSessionID = &chatID
	// The run's own chat at work holds the review park in progress; once the
	// run is blocked that chat may be wedged mid-turn, so the block's FIX shows.
	for _, state := range []machine.State{machine.ReadyForReview, machine.Blocked} {
		row.State = state
		resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		want := pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS
		if state == machine.Blocked {
			want = pb.AttentionKind_ATTENTION_KIND_FIX
		}
		if got := onlySession(t, resp.Msg.Sessions).GetAttention(); got.GetKind() != want {
			t.Fatalf("state=%v attention=%v, want %v", state, got, want)
		}
	}
}

// A blocked run another chat is repairing reads in progress while that chat
// works, and the block's FIX comes back once it stops; the run's own chat
// reporting working never hides the block.
func TestAttentionBlockedRunHeldWhileAnotherChatWorks(t *testing.T) {
	n := 4047
	reason := "Run blocked: verify parked"
	runChat, repairChat := "run", "repair"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, AgentSessionID: &runChat}
	tracker := status.NewDisplayTracker()
	tracker.Set("s", vcs.DisplayInfo{Status: vcs.DisplayStatusFailing, HeadSHA: timelineHead, HasFailures: true})
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
	s.agentChats = &listSessionsAgentChatStoreFake{chats: map[string][]*domain.AgentChat{"s": {
		{SessionID: "s", AgentSessionID: runChat},
		{SessionID: "s", AgentSessionID: repairChat},
	}}}
	s.chatStatus = status.NewTracker()
	kind := func() pb.AttentionKind {
		t.Helper()
		resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return onlySession(t, resp.Msg.Sessions).GetAttention().GetKind()
	}
	for _, step := range []struct {
		run, repair pb.ChatStatus
		want        pb.AttentionKind
	}{
		{pb.ChatStatus_CHAT_STATUS_IDLE, pb.ChatStatus_CHAT_STATUS_WORKING, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		{pb.ChatStatus_CHAT_STATUS_IDLE, pb.ChatStatus_CHAT_STATUS_IDLE, pb.AttentionKind_ATTENTION_KIND_FIX},
		{pb.ChatStatus_CHAT_STATUS_WORKING, pb.ChatStatus_CHAT_STATUS_IDLE, pb.AttentionKind_ATTENTION_KIND_FIX},
	} {
		s.chatStatus.Update(runChat, step.run, at(20))
		s.chatStatus.Update(repairChat, step.repair, at(20))
		if got := kind(); got != step.want {
			t.Fatalf("run %v, repair %v: attention %v, want %v", step.run, step.repair, got, step.want)
		}
	}
}

func TestAttentionResumeActionsMatchResumableStates(t *testing.T) {
	for _, kind := range []string{"blocked", "repair-exhausted", "auth-wedge", "archived", "no-prompt"} {
		t.Run(kind, func(t *testing.T) {
			id := "run"
			row := &models.Session{IsAutomationEnabled: true, ID: "s", State: machine.Blocked, AgentSessionID: &id, Plan: "/boss-build TEST-1", WorktreePath: "/tmp/work"}
			p := SessionToProto(row)
			switch kind {
			case "repair-exhausted":
				row.State = machine.FixingChecks
				row.LastRepairAttemptCount = 5
				n := 1
				row.PRNumber = &n
			case "auth-wedge":
				row.State = machine.ImplementingPlan
				p.RotationEvents = []*pb.RotationEvent{{Outcome: pb.RotationOutcome_ROTATION_OUTCOME_RESPAWN_CAP_EXHAUSTED, CreatedAt: timestamppb.New(time.Now())}}
			case "archived":
				now := time.Now()
				row.ArchivedAt = &now
			case "no-prompt":
				row.Plan = ""
			}
			s := &Server{}
			s.hydrateAttention(context.Background(), p, attentionDeps{row: row})
			if p.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
				t.Fatalf("attention=%v", p.Attention)
			}
			offered := slices.Contains(p.Attention.Actions, pb.AttentionAction_ATTENTION_ACTION_RESUME)
			want := kind != "archived" && kind != "no-prompt"
			if offered != want {
				t.Fatalf("offered=%v want=%v", offered, want)
			}
		})
	}
}

func TestAttentionResumeLedgerKeepsOriginalBudgetKey(t *testing.T) {
	original := "first"
	latest := "third"
	cron := "cron-job"
	reason := "automatic resume ledger: attempt budget exhausted"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", State: machine.Blocked, AgentSessionID: &latest, CronJobID: &cron, Plan: "prompt", WorktreePath: "/tmp/work", BlockedReason: &reason}
	ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{{AttemptedAt: at(10), FailureClass: "auth_expired"}, {AttemptedAt: at(12), FailureClass: "auth_expired"}}}
	s := &Server{resumeAttempts: ledger}
	p := SessionToProto(row)
	p.LastAgentActivityAt = timestamppb.New(at(13))
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: []*domain.AgentChat{{ID: "first", AgentSessionID: original, CreatedAt: at(1)}, {ID: "third", AgentSessionID: latest, CreatedAt: at(12)}}})
	if ledger.key != "cron-job:first" || !strings.Contains(p.Attention.Sentence, "same 401") {
		t.Fatalf("key=%q attention=%v", ledger.key, p.Attention)
	}
}

// TestAttentionResumeGaveUpNeverSaysFactory: the FIX for a run whose
// automatic resumes gave up reaches users through bosso and the web, which
// never say "factory". A client pinned before V20260924 still reads the
// sentence it was served.
func TestAttentionResumeGaveUpNeverSaysFactory(t *testing.T) {
	run, cron := "run", "cron-job"
	reason := "automatic resume ledger: attempt budget exhausted"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", State: machine.Blocked, AgentSessionID: &run, CronJobID: &cron, Plan: "prompt", WorktreePath: "/tmp/work", BlockedReason: &reason}
	ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{{AttemptedAt: at(10), FailureClass: "disk_full"}, {AttemptedAt: at(12), FailureClass: "disk_full"}}}
	p := SessionToProto(row)
	p.LastAgentActivityAt = timestamppb.New(at(13))
	(&Server{resumeAttempts: ledger}).hydrateAttention(context.Background(), p, attentionDeps{row: row})
	got := p.GetAttention().GetSentence()
	if p.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX || !strings.Contains(got, "every attempt got the same disk-full error, so automatic retries stopped. Free disk space on ") {
		t.Fatalf("attention = %v, want the gave-up FIX", p.Attention)
	}
	if strings.Contains(strings.ToLower(got), "factory") {
		t.Fatalf("sentence = %q says factory", got)
	}
	old := strings.Replace(got, ", so automatic retries stopped. ", ", so the factory stopped retrying. ", 1)
	if pinned := sentenceAt(p, apiversion.V20260923); pinned != old {
		t.Fatalf("V20260923 sentence = %q, want %q", pinned, old)
	}
}

func TestAttentionResumeDoesNotExhaustLiveReplacement(t *testing.T) {
	id := "third"
	row := &models.Session{IsAutomationEnabled: true, ID: "s", State: machine.ImplementingPlan, AgentSessionID: &id, Plan: "prompt", WorktreePath: "/tmp/work"}
	ledger := &attentionResumeStore{rows: []*domain.ResumeAttempt{{AttemptedAt: at(10), FailureClass: "crash"}, {AttemptedAt: at(12), FailureClass: "crash"}, {AttemptedAt: at(20), FailureClass: "unknown"}}}
	s := &Server{resumeAttempts: ledger}
	p := SessionToProto(row)
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row})
	if p.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX {
		t.Fatalf("third replacement has not failed: %v", p.Attention)
	}
}

// TestAttentionRunBlockedSaysRunBlockedOnce pins the operator's MAD-1751 row:
// finalize stores a blocked run's reason as "run blocked: <reason>", and the
// FIX sentence prefixed "Run blocked: " onto it again. A client pinned before
// V20260923 still reads the sentence built from the whole reason.
func TestAttentionRunBlockedSaysRunBlockedOnce(t *testing.T) {
	for stored, want := range map[string]string{
		sessionreason.RunBlocked("MAD-1751 implemented; the PR awaits a person"): "Run blocked: MAD-1751 implemented; the PR awaits a person",
		"Blocked: needs a rerun":           "Run blocked: needs a rerun",
		"  RUN BLOCKED:  blocked: twice  ": "Run blocked: twice",
		"draft PR creation failed: boom":   "Run blocked: draft PR creation failed: boom",
	} {
		for _, state := range []machine.State{machine.Blocked, machine.Orphaned} {
			t.Run(state.String()+"/"+stored, func(t *testing.T) {
				reason := stored
				row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: state, BlockedReason: &reason}
				p := SessionToProto(row)
				(&Server{}).hydrateAttention(context.Background(), p, attentionDeps{row: row})
				if got := p.GetAttention().GetSentence(); got != want {
					t.Fatalf("sentence = %q, want %q", got, want)
				}
				if got, old := sentenceAtV20260922(p), strings.TrimSpace("Run blocked: "+stored); got != old {
					t.Fatalf("V20260922 sentence = %q, want %q", got, old)
				}
			})
		}
	}
}

// sentenceAtV20260922 is p's attention sentence as bosso serves it to a client
// pinned to the last version before RunBlockedLabelChange.
func sentenceAtV20260922(p *pb.Session) string {
	return sentenceAt(p, apiversion.V20260922)
}

// sentenceAt is p's attention sentence as bosso serves it to a client pinned
// to v.
func sentenceAt(p *pb.Session, v apiversion.Version) string {
	resp := &pb.ProxyGetSessionResponse{Session: p}
	apiversion.ProductionChanges().Apply(bossanovav1connect.OrchestratorServiceProxyGetSessionProcedure, resp, v)
	return resp.GetSession().GetAttention().GetSentence()
}

// TestAttentionDeadBootstrapOffersOnlyDismiss pins the 2026-10-16 madverts
// row: a cron session the stranded-bootstrap reaper blocked after a daemon
// restart has no agent chat, no tmux pane and no worktree. Offering OPEN_CHAT
// minted a chat that failed on "worktree directory missing", and "open the
// chat, then resume" named two impossible steps.
func TestAttentionDeadBootstrapOffersOnlyDismiss(t *testing.T) {
	reason := sessionreason.BootstrapStranded()
	cronJob := "cron-mv-sweep-build"
	for name, cron := range map[string]*string{"cron": &cronJob, "interactive": nil} {
		t.Run(name, func(t *testing.T) {
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, CronJobID: cron, Plan: "/boss-build --assignee me",
				WorktreePath: "/Users/dave/.bossanova/worktrees/madverts-core/cron-mv-sweep-build-1792103581", BlockedReason: &reason}
			p := SessionToProto(row)
			(&Server{}).hydrateAttention(context.Background(), p, attentionDeps{row: row})
			a := p.GetAttention()
			if a.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
				t.Fatalf("kind = %v, want FIX", a.GetKind())
			}
			if want := []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_DISMISS}; !slices.Equal(a.GetActions(), want) {
				t.Fatalf("actions = %v, want %v", a.GetActions(), want)
			}
			for _, advice := range []string{"open the chat", "resume", "archive it"} {
				if strings.Contains(a.GetSentence(), advice) {
					t.Fatalf("sentence = %q advises %q; it must state only what happened", a.GetSentence(), advice)
				}
			}
			if a.GetTargetChatId() != "" {
				t.Fatalf("target chat = %q, want none", a.GetTargetChatId())
			}
			want := "Session died before setup finished and left no worktree or chat"
			if cron != nil {
				want = "Run died before setup finished and left no worktree or chat"
			}
			if a.GetSentence() != want {
				t.Fatalf("sentence = %q, want %q", a.GetSentence(), want)
			}
		})
	}
}

// TestAttentionFixTargetsALiveChat pins the PR #3220 row: a blocked run whose
// own chat was deleted (or never recorded) named that dead chat, and a client
// that attached the target started a brand-new chat. The FIX now names the
// newest chat the session still has, and offers no OPEN_CHAT when it has none.
func TestAttentionFixTargetsALiveChat(t *testing.T) {
	now := time.Now()
	linear := &domain.AgentChat{AgentSessionID: "63e53de4-d0cf-4e0e-b808-19c7a5bd23c6", Title: "Linear issue:", CreatedAt: now.Add(-30 * time.Hour)}
	repair := &domain.AgentChat{AgentSessionID: "0c8fff08-ce89-4ce2-a7e3-95d37ddd928a", Title: "Repair: [BOS-1590]", CreatedAt: now.Add(-13 * time.Hour)}
	for _, tc := range []struct {
		name       string
		runChat    string
		chats      []*domain.AgentChat
		wantTarget string
	}{
		{name: "run chat deleted", runChat: "ce2c3b43-9ed1-495e-ab1f-058c51d5b76a", chats: []*domain.AgentChat{linear, repair}, wantTarget: repair.AgentSessionID},
		{name: "no run chat", chats: []*domain.AgentChat{repair, linear}, wantTarget: repair.AgentSessionID},
		{name: "run chat live", runChat: linear.AgentSessionID, chats: []*domain.AgentChat{repair, linear}, wantTarget: linear.AgentSessionID},
		{name: "no chats", runChat: "ce2c3b43-9ed1-495e-ab1f-058c51d5b76a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason := "automatic repair left the PR conflicted on ba57887117c4 through 5 base branch moves; resolve the conflict by hand"
			row := &models.Session{IsAutomationEnabled: true, ID: "88b396dee7326f4f", RepoID: "r", State: machine.Blocked, BlockedReason: &reason}
			if tc.runChat != "" {
				row.AgentSessionID = &tc.runChat
			}
			p := SessionToProto(row)
			(&Server{}).hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: tc.chats})
			a := p.GetAttention()
			if a.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX {
				t.Fatalf("kind = %v, want FIX", a.GetKind())
			}
			if got := a.GetTargetChatId(); got != tc.wantTarget {
				t.Fatalf("target chat = %q, want %q", got, tc.wantTarget)
			}
			if got, want := slices.Contains(a.GetActions(), pb.AttentionAction_ATTENTION_ACTION_OPEN_CHAT), tc.wantTarget != ""; got != want {
				t.Fatalf("offers OPEN_CHAT = %v, want %v (actions %v)", got, want, a.GetActions())
			}
		})
	}
}

// TestAttentionProgressLabelMatchesChatState serves a quick chat (no PR) in each
// chat state and checks the in-progress label names that state, as the display
// label does: a stopped chat reads "stopped", never "idle".
func TestAttentionProgressLabelMatchesChatState(t *testing.T) {
	for _, tc := range []struct {
		chat pb.ChatStatus
		want string
	}{
		{pb.ChatStatus_CHAT_STATUS_STOPPED, "stopped"},
		{pb.ChatStatus_CHAT_STATUS_IDLE, "idle"},
		{pb.ChatStatus_CHAT_STATUS_WORKING, "working"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			chatID := "chat-" + tc.want
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.ImplementingPlan, AgentSessionID: &chatID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			chats := map[string][]*domain.AgentChat{"s": {{ID: "c", SessionID: "s", AgentSessionID: chatID}}}
			tracker := status.NewTracker()
			tracker.Update(chatID, tc.chat, time.Now())
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, chats, status.NewDisplayTracker(), tracker)
			resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			att := onlySession(t, resp.Msg.Sessions).GetAttention()
			if att.GetKind() != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS || att.GetProgressLabel() != tc.want {
				t.Fatalf("attention = %v %q, want IN_PROGRESS %q", att.GetKind(), att.GetProgressLabel(), tc.want)
			}
		})
	}
}

// TestListSessionsStartingSessionReadsInitializing reproduces the operator's
// report on session ac6868d616344c8c ("Build MAD-1849"): while its worktree was
// being created the served display_label read "initializing", but its
// IN_PROGRESS attention said "stopped", and the TUI home row renders the
// attention's progress label. A session the daemon is still starting must read
// initializing on both; once the start ends with no chat it reads stopped.
func TestListSessionsStartingSessionReadsInitializing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		state     machine.State
		starting  bool
		wantLabel string
		wantSpin  bool
	}{
		{"creating worktree", machine.CreatingWorktree, true, "initializing", true},
		{"starting agent", machine.StartingAgent, true, "initializing", true},
		{"start finished with no chat", machine.ImplementingPlan, false, "stopped", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &models.Session{IsAutomationEnabled: true, ID: "ac6868d616344c8c", RepoID: "r", State: tc.state, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			display := status.NewDisplayTracker()
			if tc.starting {
				display.SetSettingUp(row.ID, true)
			}
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, display, status.NewTracker())
			resp, err := s.ListSessions(context.Background(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			p := onlySession(t, resp.Msg.Sessions)
			if tc.starting && (p.GetDisplayLabel() != tc.wantLabel || p.GetDisplayIntent() != pb.DisplayIntent_DISPLAY_INTENT_INFO || !p.GetDisplaySpinner()) {
				t.Fatalf("display = %q %v spinner=%v, want %q INFO spinner", p.GetDisplayLabel(), p.GetDisplayIntent(), p.GetDisplaySpinner(), tc.wantLabel)
			}
			att := p.GetAttention()
			if att.GetKind() != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS || att.GetProgressLabel() != tc.wantLabel {
				t.Fatalf("attention = %v %q, want IN_PROGRESS %q", att.GetKind(), att.GetProgressLabel(), tc.wantLabel)
			}
		})
	}
}

// TestAttentionConflictNoRepairWillTake pins madverts-core#6672: a conflicted
// PR on an attended session still in ImplementingPlan, which the repair plugin
// never acts on, read IN_PROGRESS "idle". It is a FIX until its agent works on
// it; a state repair acts on keeps reading in progress.
func TestAttentionConflictNoRepairWillTake(t *testing.T) {
	fix, progress := pb.AttentionKind_ATTENTION_KIND_FIX, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS
	for _, tc := range []struct {
		name  string
		state machine.State
		chat  pb.ChatStatus
		want  pb.AttentionKind
	}{
		{"implementing, agent idle", machine.ImplementingPlan, pb.ChatStatus_CHAT_STATUS_IDLE, fix},
		{"implementing, agent working", machine.ImplementingPlan, pb.ChatStatus_CHAT_STATUS_WORKING, progress},
		{"ready for review, repair takes it", machine.ReadyForReview, pb.ChatStatus_CHAT_STATUS_IDLE, progress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, chatID := 6672, "chat-1"
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: tc.state, PRNumber: &n, AgentSessionID: &chatID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			chats := map[string][]*domain.AgentChat{"s": {{ID: "c", SessionID: "s", AgentSessionID: chatID}}}
			display := status.NewDisplayTracker()
			conflicted := false
			display.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, HeadSHA: timelineHead, Mergeable: &conflicted})
			chatStatus := status.NewTracker()
			chatStatus.Update(chatID, tc.chat, time.Now())
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, chats, display, chatStatus)
			s.repos = &listSessionsRepoStoreFake{repos: map[string]*models.Repo{"r": {ID: "r", DisplayName: "repo", CanAutoRepair: true}}}
			resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			facts, err := s.timelineFacts(t.Context(), row)
			if err != nil {
				t.Fatal(err)
			}
			if (facts.VerifyAdmission.State == attention.AdmissionExcluded) != (tc.want == pb.AttentionKind_ATTENTION_KIND_MERGE) {
				t.Fatalf("timeline admission=%v disagrees with board attention=%v", facts.VerifyAdmission, tc.want)
			}
			got := onlySession(t, resp.Msg.Sessions).GetAttention()
			if got.GetKind() != tc.want {
				t.Fatalf("attention = %v, want kind %v", got, tc.want)
			}
			if tc.want == fix && got.GetSentence() != "It has a merge conflict, and no agent is resolving it." {
				t.Fatalf("sentence = %q, want %q", got.GetSentence(), "It has a merge conflict, and no agent is resolving it.")
			}
		})
	}
}

func TestAttentionBlockedRunClearsWhenPRGreen_Sessions_AC216404(t *testing.T) {
	mergeable := true
	head, oldHead := timelineHead, "old"
	reason := "run blocked: MAD-1751 implemented; inherited dashboard-e2e Rendering timeout remains after repair cap"
	fix, progress := pb.AttentionKind_ATTENTION_KIND_FIX, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS
	for _, tc := range []struct {
		name      string
		attempt   *string
		status    vcs.DisplayStatus
		mergeable *bool
		failures  bool
		changes   bool
		want      pb.AttentionKind
	}{
		{"green without recorded attempt", nil, vcs.DisplayStatusPassing, &mergeable, false, false, progress},
		{"green on attempt head", &head, vcs.DisplayStatusPassing, &mergeable, false, false, progress},
		{"draft without recorded attempt", nil, vcs.DisplayStatusDraft, &mergeable, false, false, fix},
		{"draft on attempt head", &head, vcs.DisplayStatusDraft, &mergeable, false, false, fix},
		// Checks still running: whether the block needs the operator is not
		// known until they settle.
		{"checking", &head, vcs.DisplayStatusChecking, &mergeable, false, false, progress},
		{"checking, mergeability unknown", &head, vcs.DisplayStatusChecking, nil, false, false, progress},
		{"checking with a check failed", &head, vcs.DisplayStatusChecking, &mergeable, true, false, fix},
		{"checking with changes requested", &head, vcs.DisplayStatusChecking, &mergeable, false, true, fix},
		{"unknown mergeability", &head, vcs.DisplayStatusPassing, nil, false, false, fix},
		{"failing", &head, vcs.DisplayStatusFailing, &mergeable, true, false, fix},
		{"head moved", &oldHead, vcs.DisplayStatusPassing, &mergeable, false, false, progress},
		{"head moved, conflicting", &oldHead, vcs.DisplayStatusConflict, &mergeable, false, false, fix},
		{"head moved, failing", &oldHead, vcs.DisplayStatusFailing, &mergeable, true, false, fix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 1
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, LastAttemptHeadSHA: tc.attempt}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: tc.status, HeadSHA: head, Mergeable: tc.mergeable, HasFailures: tc.failures, HasChangesRequested: tc.changes})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
			resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			served := onlySession(t, resp.Msg.Sessions)
			got := served.GetAttention()
			if got.GetKind() != tc.want {
				t.Fatalf("attention = %v, want kind %v", got, tc.want)
			}
			if tc.want == fix && got.GetSentence() != "Run blocked: MAD-1751 implemented; inherited dashboard-e2e Rendering timeout remains after repair cap" {
				t.Fatalf("sentence = %q", got.GetSentence())
			}
			if old := sentenceAtV20260922(onlySession(t, resp.Msg.Sessions)); tc.want == fix && old != "Run blocked: "+reason {
				t.Fatalf("V20260922 sentence = %q", old)
			}
			if hint := served.GetAttentionStatus(); (hint != nil) != (tc.want == fix) {
				t.Fatalf("legacy attention_status = %v, want present only while the block needs the operator", hint)
			}
			if hint := hintAtV20260922(served); hint.GetReason() != pb.AttentionReason_ATTENTION_REASON_BLOCKED_MAX_ATTEMPTS || hint.GetSummary() != reason {
				t.Fatalf("V20260922 attention_status = %v, want the blocked hint every Blocked session carried", hint)
			}
			facts, err := s.timelineFacts(t.Context(), row)
			if err != nil {
				t.Fatal(err)
			}
			steps := buildTimeline(facts)
			blockedStep := false
			for _, st := range steps {
				blockedStep = blockedStep || st.GetTitle() == "Blocked"
			}
			if blockedStep != (tc.want == fix) {
				t.Fatalf("timeline Blocked step = %v, want %v: %v", blockedStep, tc.want == fix, steps)
			}
		})
	}
}

// hintAtV20260922 is p's legacy attention_status as bosso serves it to a
// client pinned to the last version before EndedBlockHintChange.
func hintAtV20260922(p *pb.Session) *pb.AttentionStatus {
	resp := &pb.ProxyGetSessionResponse{Session: p}
	apiversion.ProductionChanges().Apply(bossanovav1connect.OrchestratorServiceProxyGetSessionProcedure, resp, apiversion.V20260922)
	return resp.GetSession().GetAttentionStatus()
}

// TestAttentionBlockedRunReadsInProgressWhileItsAgentWorks pins the #6655 row:
// a blocked run whose own agent works again (the blocked-run sweep's mark for
// this block) reads in progress with no hint and no timeline Blocked step,
// even with its repair budget spent and CI red. A mark from an earlier block
// does not count. A client pinned to V20260922 still gets the blocked hint.
func TestAttentionBlockedRunReadsInProgressWhileItsAgentWorks(t *testing.T) {
	blockedAt := time.Date(2026, 10, 17, 14, 3, 52, 0, time.UTC)
	reason := "run blocked: flows CI remains red after 5 repair passes"
	for _, tc := range []struct {
		name    string
		mark    time.Time
		status  vcs.DisplayStatus
		working bool
	}{
		{"agent working, draft PR", blockedAt, vcs.DisplayStatusDraft, true},
		{"agent working, CI failing and repair spent", blockedAt, vcs.DisplayStatusFailing, true},
		{"mark from an earlier block", blockedAt.Add(-time.Hour), vcs.DisplayStatusDraft, false},
		{"no mark", time.Time{}, vcs.DisplayStatusDraft, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, at := 1, blockedAt
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, StateEnteredAt: &at, LastRepairAttemptCount: 5}
			tracker := status.NewDisplayTracker()
			tracker.Set(row.ID, vcs.DisplayInfo{Status: tc.status, HeadSHA: timelineHead})
			tracker.SetBlockedRunWorking(row.ID, tc.mark)
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, tracker, nil)
			resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			served := onlySession(t, resp.Msg.Sessions)
			want := pb.AttentionKind_ATTENTION_KIND_FIX
			if tc.working {
				want = pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS
			}
			if got := served.GetAttention(); got.GetKind() != want {
				t.Fatalf("attention = %v, want kind %v", got, want)
			}
			if hint := served.GetAttentionStatus(); (hint == nil) != tc.working {
				t.Fatalf("legacy attention_status = %v, want absent only while the agent works", hint)
			}
			if hint := hintAtV20260922(served); hint.GetReason() != pb.AttentionReason_ATTENTION_REASON_BLOCKED_MAX_ATTEMPTS ||
				hint.GetSummary() != reason || !hint.GetSince().AsTime().Equal(blockedAt) {
				t.Fatalf("V20260922 attention_status = %v, want the blocked hint since the block", hint)
			}
			facts, err := s.timelineFacts(t.Context(), row)
			if err != nil {
				t.Fatal(err)
			}
			blockedStep := false
			for _, st := range buildTimeline(facts) {
				blockedStep = blockedStep || st.GetTitle() == "Blocked"
			}
			if blockedStep == tc.working {
				t.Fatalf("timeline Blocked step = %v, want it only while the agent is not working", blockedStep)
			}
		})
	}
}

// TestAttentionBlockedRunParkedOnItsCallbackReadsWaiting: a marked Blocked run
// whose own chat waits on a callback it armed reads in progress "waiting",
// not FIX.
func TestAttentionBlockedRunParkedOnItsCallbackReadsWaiting(t *testing.T) {
	blockedAt := time.Date(2026, 10, 17, 14, 3, 52, 0, time.UTC)
	reason := "run blocked: unit2 timed out, same-head retry pending"
	for _, tc := range []struct {
		name string
		mark time.Time
		want pb.AttentionKind
	}{
		{"marked", blockedAt, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		{"unmarked", time.Time{}, pb.AttentionKind_ATTENTION_KIND_FIX},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, at, chatID := 1, blockedAt, "agent-run"
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, StateEnteredAt: &at, AgentSessionID: &chatID}
			chats := map[string][]*domain.AgentChat{"s": {{ID: "c", SessionID: "s", AgentSessionID: chatID}}}
			chatStatus := status.NewTracker()
			chatStatus.Update(chatID, pb.ChatStatus_CHAT_STATUS_WAITING, time.Now())
			display := status.NewDisplayTracker()
			display.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusDraft, HeadSHA: timelineHead})
			display.SetBlockedRunWorking(row.ID, tc.mark)
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, chats, display, chatStatus)
			resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			att := onlySession(t, resp.Msg.Sessions).GetAttention()
			if att.GetKind() != tc.want {
				t.Fatalf("attention = %v, want kind %v", att, tc.want)
			}
			if tc.want == pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS && att.GetProgressLabel() != "waiting" {
				t.Fatalf("progress label = %q, want waiting", att.GetProgressLabel())
			}
		})
	}
}

// TestHydrateBaseAttentionDropsAnEndedBlock pins the reverse-stream half of the
// legacy hint: a Blocked session whose non-draft PR is green and mergeable, or
// whose run's agent works again in this block, does not need the operator, so
// the web read model gets no blocked hint for it.
func TestHydrateBaseAttentionDropsAnEndedBlock(t *testing.T) {
	reason := "run blocked: inherited flows failure"
	blockedAt := time.Date(2026, 10, 17, 14, 3, 52, 0, time.UTC)
	sess := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: machine.Blocked, BlockedReason: &reason, StateEnteredAt: &blockedAt}
	mergeable := true
	for _, tc := range []struct {
		name     string
		display  *status.DisplayEntry
		wantHint bool
	}{
		{"never polled", nil, true},
		{"draft", &status.DisplayEntry{Status: vcs.DisplayStatusDraft, HeadSHA: timelineHead, Mergeable: &mergeable}, true},
		{"green and mergeable", &status.DisplayEntry{Status: vcs.DisplayStatusPassing, HeadSHA: timelineHead, Mergeable: &mergeable}, false},
		{"run's agent working", &status.DisplayEntry{Status: vcs.DisplayStatusDraft, HeadSHA: timelineHead, BlockedRunWorkingAt: blockedAt}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := SessionToProto(sess)
			HydrateBaseAttention(p, sess, &models.Repo{ID: "r"}, tc.display)
			if got := p.GetAttentionStatus() != nil; got != tc.wantHint {
				t.Fatalf("attention_status present = %v, want %v", got, tc.wantHint)
			}
		})
	}
}

func TestListSessions_Sessions_AC163_ConflictWithdrawsPark(t *testing.T) {
	for _, tc := range []struct {
		name               string
		state              machine.State
		repair, verifyOnly bool
		wantKind           pb.AttentionKind
		wantLabel          string
		failedHead         string
		activeRepair       bool
		runnerError        string
		exitError          string
		pluginMissing      bool
	}{
		{"automatic repair", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", "", false, "", "", false},
		{"verify only", machine.ReadyForReview, true, true, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "stopped", "", false, "", "", false},
		{"repair disabled", machine.ReadyForReview, false, false, pb.AttentionKind_ATTENTION_KIND_FIX, "", "", false, "", "", false},
		{"state repair skips", machine.ImplementingPlan, true, false, pb.AttentionKind_ATTENTION_KIND_FIX, "", "", false, "", "", false},
		{"failed same head", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_FIX, "", timelineHead, false, "", "", false},
		{"live retry on failed head", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", timelineHead, true, "", "", false},
		{"head moved after failure", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", "old", false, "", "", false},
		{"verify only with lease", machine.ReadyForReview, true, true, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "stopped", timelineHead, true, "", "", false},
		{"disabled repair with lease", machine.ReadyForReview, false, false, pb.AttentionKind_ATTENTION_KIND_FIX, "", timelineHead, true, "", "", false},
		{"runner retry pending", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", timelineHead, false, "runner missing", "", false},
		{"incomplete chat retry pending", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", timelineHead, false, "", "interactive chat did not report completion before wait deadline", false},
		{"idle watchdog retry pending", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "rebasing", timelineHead, false, "", "agent went idle without completing", false},
		{"repair plugin not loaded", machine.ReadyForReview, true, false, pb.AttentionKind_ATTENTION_KIND_FIX, "", "", false, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 1
			row := &models.Session{IsAutomationEnabled: true, ID: "s", RepoID: "r", State: tc.state, PRNumber: &n, IsVerifyOnly: tc.verifyOnly}
			if tc.failedHead != "" {
				row.LastRepairAttemptCount = 1
				row.LastRepairHeadSHA = tc.failedHead
				row.LastRepairDisplayStatus = int32(pb.DisplayStatus_DISPLAY_STATUS_CONFLICT)
				row.LastRepairExitError = "exit status 1"
			}
			row.LastRepairRunnerError = tc.runnerError
			if tc.exitError != "" {
				row.LastRepairExitError = tc.exitError
			}
			display := status.NewDisplayTracker()
			display.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusNeedsHuman, VerifyReason: "human-review:always-human-path", HeadSHA: timelineHead})
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, nil, display, nil)
			s.repairWorkflowLoaded = func() bool { return !tc.pluginMissing }
			s.repairLease = status.NewRepairLeaseManager()
			if tc.activeRepair {
				if err := s.repairLease.Acquire(row.ID, "repairer"); err != nil {
					t.Fatal(err)
				}
			}
			s.repos = &listSessionsRepoStoreFake{repos: map[string]*models.Repo{"r": {ID: "r", CanAutoRepair: tc.repair}}}
			parked, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			if got := onlySession(t, parked.Msg.Sessions).GetAttention(); len(got.GetParkCodes()) == 0 {
				t.Fatalf("initial park missing: %v", got)
			}
			mergeable := false
			display.Set(row.ID, vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, VerifyReason: "human-review:always-human-path", HeadSHA: timelineHead, Mergeable: &mergeable})
			resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			got := onlySession(t, resp.Msg.Sessions).GetAttention()
			if got.GetKind() != tc.wantKind || got.GetProgressLabel() != tc.wantLabel {
				t.Fatalf("attention = %v, want %v %q", got, tc.wantKind, tc.wantLabel)
			}
			if len(got.GetParkCodes()) != 0 || slices.Contains(got.GetActions(), pb.AttentionAction_ATTENTION_ACTION_MERGE) {
				t.Fatalf("conflict still serves park or merge: %v", got)
			}
			if got.GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX && got.GetSentence() != "It has a merge conflict, and no agent is resolving it." {
				t.Fatalf("fix = %v", got)
			}
			if tc.name == "live retry on failed head" {
				s.repairLease.Release(row.ID, "repairer")
				resp, err = s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				if got = onlySession(t, resp.Msg.Sessions).GetAttention(); got.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX || got.GetProgressLabel() != "" {
					t.Fatalf("released repair still owns conflict: %v", got)
				}
			}
		})
	}
}

func TestHydrateAttentionCallbackWait_Sessions_AC225801(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"awaiting checks_passed_ready on acme/app#3795", "waiting: CI"},
		{"awaiting ready_for_review on acme/app#3795", "waiting: ready"},
		{"awaiting merged on acme/app#2960", "waiting: #2960"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			s := stuckWaitServer(t, vcs.DisplayInfo{Status: vcs.DisplayStatusChecking}, "none", "")
			park(s.chatStatus, "verify-chat", tc.reason)
			got := listStuckAttention(t, s)
			if got.GetProgressLabel() != tc.want {
				t.Fatalf("attention=%v want %q", got, tc.want)
			}
		})
	}
}
