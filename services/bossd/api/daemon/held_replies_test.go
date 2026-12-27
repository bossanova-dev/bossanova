package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/adapter/dotenv"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
)

// What a heldPane shows.
const (
	paneFree       = "free composer"
	panePermission = "permission menu"
	paneQuestion   = "question menu"
	paneDraft      = "unsent draft"
)

// heldPane is a chat's terminal as the send path meets it: it consults the menu
// check, refuses a draft, and asks for the claim before it types.
type heldPane struct {
	fakeTmuxClient
	mu      sync.Mutex
	shows   string
	outcome domain.SubmitOutcome
	keys    []string
	typed   []string
	// beforeClaim runs once the pane was found free, whileTyping once claimed.
	beforeClaim, whileTyping func()
	// starts counts the tries at starting the agent; the first failStarts fail.
	starts, failStarts int
	// cannotSwitch keeps the agent that a switch starts from ever being ready.
	cannotSwitch atomic.Bool
	// runs names the pane the agent was last started in. It is empty while the
	// pane of the fixture's own chat is the only one there has been.
	runs      string
	typedInto []string
}

func (p *heldPane) startedIn(name string) {
	p.mu.Lock()
	p.runs = name
	p.mu.Unlock()
	p.fakeTmuxClient.mu.Lock()
	p.hasSession = true
	p.fakeTmuxClient.mu.Unlock()
}

func (p *heldPane) HasSession(ctx context.Context, name string) bool {
	p.mu.Lock()
	isOther := p.runs != "" && p.runs != name
	p.mu.Unlock()
	return !isOther && p.fakeTmuxClient.HasSession(ctx, name)
}

func (p *heldPane) NewSessionWithCmd(ctx context.Context, name, workDir string, cmd []string, env map[string]string) error {
	p.mu.Lock()
	p.starts++
	isFailing := p.starts <= p.failStarts
	p.mu.Unlock()
	if isFailing {
		return errors.New("fork: resource temporarily unavailable")
	}
	p.startedIn(name)
	return p.fakeTmuxClient.NewSessionWithCmd(ctx, name, workDir, cmd, env)
}

func (p *heldPane) startCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.starts
}

// tmuxClient is a tmux client for the lifecycle, over the same terminal.
func (p *heldPane) tmuxClient() *tmux.Client {
	return tmux.NewClient(tmux.WithSessionStartReadyDeadline(replacementStartWait), tmux.WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		if args[0] == "kill-session" {
			_ = p.KillSession(ctx, args[len(args)-1])
		}
		// The session itself is made by a script on stdin; its pane is piped next.
		if args[0] == "pipe-pane" {
			p.startedIn(args[slices.Index(args, "-t")+1])
		}
		if args[0] == "has-session" && !p.HasSession(ctx, args[len(args)-1]) {
			return exec.CommandContext(ctx, "sh", "-c", "echo \"can't find session\" >&2; exit 1")
		}
		if args[0] == "capture-pane" && !p.cannotSwitch.Load() {
			return exec.CommandContext(ctx, "echo", "❯ ")
		}
		return exec.CommandContext(ctx, "true")
	}))
}

func (p *heldPane) show(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shows = what
}

func (p *heldPane) screen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shows
}

func (p *heldPane) CapturePane(context.Context, string) (string, error) { return p.screen(), nil }

func (p *heldPane) SendPaneInputs(_ context.Context, _ string, inputs []domain.PaneInput) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, in := range inputs {
		p.keys = append(p.keys, in.Key)
	}
	p.shows = paneFree
	return nil
}

// CheckFreeComposer fails closed: a menu check that errors refuses.
func (p *heldPane) CheckFreeComposer(ctx context.Context, _, _ string, modal domain.ModalDetector) error {
	screen := p.screen()
	if modal == nil {
		return errors.New("no menu check")
	}
	if isShown, err := modal(ctx, []byte(screen)); err != nil {
		return err
	} else if isShown {
		return &freshPaneDeliveryError{domain.OutcomeBlockedByModal}
	}
	switch screen {
	case paneFree:
		return nil
	case paneDraft:
		return &freshPaneDeliveryError{domain.OutcomeComposerOccupied}
	default:
		return errors.New("no composer on screen")
	}
}

func (p *heldPane) SendMessageWithHooks(ctx context.Context, sessionName, text string, _ bool, readyMarker string, modal domain.ModalDetector, hooks domain.SendHooks) error {
	screen := p.screen()
	if hooks.RequiresFreeComposer {
		if err := p.CheckFreeComposer(ctx, sessionName, readyMarker, modal); err != nil {
			return err
		}
	} else if modal != nil {
		// Like the readiness gate, an error reads as "no menu".
		if isShown, err := modal(ctx, []byte(screen)); err == nil && isShown {
			return &freshPaneDeliveryError{domain.OutcomeBlockedByModal}
		}
	}
	if screen == paneDraft {
		return &freshPaneDeliveryError{domain.OutcomeComposerOccupied}
	}
	if p.beforeClaim != nil {
		p.beforeClaim()
	}
	if hooks.BeforeTyping != nil {
		if err := hooks.BeforeTyping(); err != nil {
			return err
		}
	}
	if p.whileTyping != nil {
		p.whileTyping()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.typed, p.typedInto = append(p.typed, text), append(p.typedInto, sessionName)
	if p.outcome != domain.OutcomeUnclassified {
		return &freshPaneDeliveryError{p.outcome}
	}
	return nil
}

func (p *heldPane) expectTyped(t *testing.T, want ...string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Equal(p.typed, want) {
		t.Fatalf("typed %q, want %q", p.typed, want)
	}
}

// heldPaneClient is the agent plugin that reads a heldPane.
type heldPaneClient struct {
	agent.RunnerClient
	mu      sync.Mutex
	menuErr error
	// beforeStart runs as an account switch starts the agent, before the new
	// chat has a row.
	beforeStart func()
	// transcriptReads counts the transcript or rollout reads.
	transcriptReads atomic.Int32
}

func (c *heldPaneClient) failMenuCheck(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.menuErr = err
}

func (c *heldPaneClient) HasQuestionPrompt(_ context.Context, req *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.menuErr != nil {
		return nil, c.menuErr
	}
	isMenu := slices.Contains([]string{panePermission, paneQuestion}, string(req.GetPaneContent()))
	return &pb.HasQuestionPromptResponse{HasPrompt: isMenu, BlocksInput: isMenu}, nil
}

func (c *heldPaneClient) ReadQuestionMenu(_ context.Context, req *pb.ReadQuestionMenuRequest) (*pb.ReadQuestionMenuResponse, error) {
	kind, isMenu := map[string]string{panePermission: "permission", paneQuestion: questionKind}[string(req.GetPaneContent())]
	if !isMenu {
		return &pb.ReadQuestionMenuResponse{}, nil
	}
	return &pb.ReadQuestionMenuResponse{Question: &pb.ChatQuestion{Id: "menu", Kind: kind, Text: "Which one?", Options: []string{"A", "B"}, IsAnswerable: true}}, nil
}

func (c *heldPaneClient) ResolveInteractiveSessionID(_ context.Context, req *pb.ResolveInteractiveSessionIDRequest) (*pb.ResolveInteractiveSessionIDResponse, error) {
	return &pb.ResolveInteractiveSessionIDResponse{Found: true, SessionId: "provider-" + req.GetRequestedSessionId()}, nil
}

func (c *heldPaneClient) ReadTranscript(context.Context, *pb.ReadTranscriptRequest) (*pb.ReadTranscriptResponse, error) {
	c.transcriptReads.Add(1)
	return &pb.ReadTranscriptResponse{Exists: false}, nil
}

// heldWorld is a daemon with one session and chat "agent-1" over a real
// database. Open the database outside the synctest bubble and build the world
// inside it.
type heldWorld struct {
	t         *testing.T
	database  *sql.DB
	ctx       context.Context
	srv       *Server
	pane      *heldPane
	client    *heldPaneClient
	replies   *db.SQLiteHeldReplyStore
	sessionID string
	repoID    string
	logsDir   string
	stop      func()
	sleep     func(time.Duration)
}

func newHeldWorld(t *testing.T, database *sql.DB) *heldWorld {
	t.Helper()
	ctx := context.Background()
	repo, err := db.NewRepoStore(database).Create(ctx, db.CreateRepoParams{
		DisplayName: "demo", LocalPath: t.TempDir(), OriginURL: "https://github.com/test/repo.git", DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sess, err := db.NewSessionStore(database).Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "work", WorktreePath: t.TempDir(), BranchName: "work", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	chats, paneName := db.NewAgentChatStore(database), domain.ChatSessionName(repo.ID, "agent-1")
	if _, err := chats.Create(ctx, db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "agent-1", Title: "chat", AgentName: "claude"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if err := chats.UpdateTmuxSessionName(ctx, "agent-1", &paneName); err != nil {
		t.Fatalf("name the chat's pane: %v", err)
	}
	w := &heldWorld{t: t, database: database, ctx: ctx, sessionID: sess.ID, repoID: repo.ID, logsDir: t.TempDir(), replies: db.NewHeldReplyStore(database)}
	w.pane = &heldPane{fakeTmuxClient: fakeTmuxClient{available: true, hasSession: true}, shows: paneFree}
	w.client = &heldPaneClient{}
	w.boot()
	return w
}

// boot starts a daemon over the world's database and terminal.
func (w *heldWorld) boot() {
	repos, sessions, chats := db.NewRepoStore(w.database), db.NewSessionStore(w.database), db.NewAgentChatStore(w.database)
	// The delivery goroutine recovers from a panic and is started again by the
	// next poll, so without this a test could pass over one.
	logger := zerolog.New(io.Discard).Hook(zerolog.HookFunc(func(_ *zerolog.Event, _ zerolog.Level, message string) {
		if strings.Contains(message, "panic") {
			w.t.Error(message)
		}
	}))
	lifecycle := session.NewLifecycle(sessions, repos, chats, nil, nil, nil, w.pane.tmuxClient(), nil, logger)
	lifecycle.SetHeldReplies(w.replies)
	lifecycle.SetAgentLogsDir(w.logsDir)
	lifecycle.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"claude": w.client}))
	lifecycle.SetAgentAccountSwitchDeps(nil, agent.NewClients(map[string]agent.RunnerClient{"claude": w.client}), nil)
	w.srv = New(Config{Repos: repos, Sessions: sessions, AgentChats: chats, ChatTrash: chats, Lifecycle: lifecycle, EnvironmentOverlay: dotenv.OverlayWithRepo, Logger: logger})
	w.srv.chatStatus = status.NewTracker()
	w.srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": w.client})
	w.srv.chatTmux = w.pane
	w.srv.wakeHook = wakeHook{spawner: w.pane, transcripts: &fakeTranscriptOracle{}, argv: claudeArgvBuilder()}
	w.keep(w.replies)
}

// keep makes store the server's queue.
func (w *heldWorld) keep(store heldReplyStore) {
	w.srv.SetHeldReplies(store, func(ctx context.Context, _ string) (context.Context, error) { return w.cloud(ctx, true), nil })
}

// run starts delivering, and stops it when the test ends or stop is called.
func (w *heldWorld) run() {
	ctx, cancel := context.WithCancel(w.ctx)
	done := w.srv.RunHeldReplies(ctx)
	w.stop = sync.OnceFunc(func() { cancel(); <-done })
	w.t.Cleanup(w.stop)
}

func (w *heldWorld) cloud(ctx context.Context, isAllowed bool) context.Context {
	ctx = domain.WithCloudTarget(ctx, domain.CloudTarget{"chat:agent-1": w.repoID, "session:" + w.sessionID: w.repoID, "repo:" + w.repoID: w.repoID})
	return domain.WithCloudRepoCheck(ctx, func(context.Context, string) bool { return isAllowed })
}

// settle gives the daemon more than one poll.
func (w *heldWorld) settle() {
	w.sleep(3 * heldReplyPoll)
	synctest.Wait()
}

func (w *heldWorld) sendRequest(ctx context.Context, edit func(*pb.SendChatMessageRequest)) (*pb.SendChatMessageResponse, error) {
	req := &pb.SendChatMessageRequest{AgentSessionId: "agent-1", Submit: true, ShouldHoldIfBlocked: true}
	edit(req)
	resp, err := w.srv.SendChatMessage(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// hold sends text, fails the test unless the daemon kept it, and lets a running
// daemon make its first attempt.
func (w *heldWorld) hold(text string, edits ...func(*pb.SendChatMessageRequest)) string {
	w.t.Helper()
	resp, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) {
		req.Message = text
		for _, edit := range edits {
			edit(req)
		}
	})
	if err != nil {
		w.t.Fatalf("send %q: %v", text, err)
	}
	if resp.GetDelivered() || resp.GetDeliveryState() != pb.SendChatMessageResponse_DELIVERY_STATE_HELD || resp.GetHeldReplyId() == "" || resp.GetNoticeText() == "" {
		w.t.Fatalf("send %q = %v, want a held reply with an id and a notice", text, resp)
	}
	synctest.Wait()
	return resp.GetHeldReplyId()
}

func (w *heldWorld) transcript() []*pb.HeldReply {
	w.t.Helper()
	resp, err := w.srv.GetChatTranscript(w.ctx, connect.NewRequest(&pb.GetChatTranscriptRequest{AgentSessionId: "agent-1"}))
	if err != nil {
		w.t.Fatalf("GetChatTranscript: %v", err)
	}
	if resp.Msg.GetExists() {
		w.t.Fatal("the fixture's transcript should not exist yet")
	}
	return resp.Msg.GetHeldReplies()
}

// expectHeld asserts the state of every held reply in the chat, in order.
func (w *heldWorld) expectHeld(states ...pb.HeldReplyState) []*pb.HeldReply {
	w.t.Helper()
	held := w.transcript()
	var got []pb.HeldReplyState
	for _, r := range held {
		got = append(got, r.GetState())
	}
	if !slices.Equal(got, states) {
		w.t.Fatalf("held replies are %v, want %v", held, states)
	}
	return held
}

func (w *heldWorld) withdraw(id string) (*pb.WithdrawHeldReplyResponse, error) {
	resp, err := w.srv.WithdrawHeldReply(w.ctx, connect.NewRequest(&pb.WithdrawHeldReplyRequest{AgentSessionId: "agent-1", HeldReplyId: id, SessionId: w.sessionID}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

const (
	stateWaiting     = pb.HeldReplyState_HELD_REPLY_STATE_WAITING
	stateDelivering  = pb.HeldReplyState_HELD_REPLY_STATE_DELIVERING
	stateFailed      = pb.HeldReplyState_HELD_REPLY_STATE_FAILED
	stateUnconfirmed = pb.HeldReplyState_HELD_REPLY_STATE_UNCONFIRMED
)

func inHeldWorld(t *testing.T, test func(w *heldWorld)) {
	t.Helper()
	database := dbtest.New(t)
	synctest.Test(t, func(t *testing.T) {
		w := newHeldWorld(t, database)
		w.sleep = func(d time.Duration) { time.Sleep(d) }
		test(w)
	})
}

func TestHeldReply_TypedOnceWhenTheTerminalIsFree_Chat_AC534601(t *testing.T) {
	for blocker, reason := range map[string]string{panePermission: heldForMenu, paneDraft: heldForDraft} {
		t.Run(blocker, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.run()
				w.pane.show(blocker)
				id := w.hold("carry on")
				w.settle()
				w.pane.expectTyped(t)
				held := w.expectHeld(stateWaiting)
				if held[0].GetId() != id || held[0].GetText() != "carry on" || held[0].GetReason() != reason {
					t.Fatalf("held reply = %v, want %q waiting because %q", held[0], "carry on", reason)
				}

				w.pane.show(paneFree)
				w.settle()
				w.settle()
				w.pane.expectTyped(t, "carry on")
				w.expectHeld()
			})
		})
	}
}

func TestHeldReply_ANudgeDeliversBeforeThePoll_Chat_AC534601(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("carry on")
		w.pane.show(paneFree)
		w.srv.NudgeHeldReplies()
		synctest.Wait()
		w.pane.expectTyped(t, "carry on")
	})
}

func TestHeldReply_AnUnclearOrRefusedDeliveryIsNotRepeated_Chat_AC534601(t *testing.T) {
	cases := map[string]struct {
		outcome domain.SubmitOutcome
		want    []pb.HeldReplyState
	}{
		"queued behind a turn": {domain.OutcomeQueued, nil},
		"not submitted":        {domain.OutcomeNotSubmitted, []pb.HeldReplyState{stateFailed}},
		"unconfirmed":          {domain.OutcomeUnconfirmed, []pb.HeldReplyState{stateUnconfirmed}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.run()
				w.pane.show(paneDraft)
				w.hold("carry on")
				w.pane.outcome = tc.outcome
				w.pane.show(paneFree)
				w.settle()
				w.settle()
				w.pane.expectTyped(t, "carry on")
				for _, reply := range w.expectHeld(tc.want...) {
					if reply.GetReason() == "" {
						t.Fatalf("reply %v does not say what happened", reply)
					}
				}
			})
		})
	}
}

func TestHeldReplies_GoInTheOrderSent_Chat_AC534602(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		w.hold("first")
		// The terminal is free again, but nothing has been delivered yet.
		w.pane.show(paneFree)
		w.hold("second")
		w.pane.expectTyped(t)
		if held := w.expectHeld(stateWaiting, stateWaiting); held[1].GetReason() != heldForEarlier {
			t.Fatalf("second reply waits for %q, want %q", held[1].GetReason(), heldForEarlier)
		}
		w.run()
		w.settle()
		w.pane.expectTyped(t, "first", "second")
		if resp, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message = "third" }); err != nil || !resp.GetDelivered() {
			t.Fatalf("send with an empty queue = %v, %v; want it delivered at once", resp, err)
		}
		w.pane.expectTyped(t, "first", "second", "third")
	})
}

func TestHeldReplies_AFailedOneDoesNotBlockTheNext_Chat_AC534602(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(paneDraft)
		w.hold("first")
		w.pane.outcome = domain.OutcomeNotSubmitted
		w.pane.show(paneFree)
		w.settle()
		w.pane.outcome = domain.OutcomeUnclassified
		if resp, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message = "second" }); err != nil || !resp.GetDelivered() {
			t.Fatalf("send after a failed reply = %v, %v; want it delivered", resp, err)
		}
		w.expectHeld(stateFailed)
	})
}

func TestSendChatMessage_WaitsForAHeldReplyBeingTyped_Chat_AC534602(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneDraft)
		w.hold("first")
		var typing sync.WaitGroup
		w.pane.whileTyping = sync.OnceFunc(func() {
			typing.Go(func() {
				// Even one that does not ask to hold cannot cut in.
				if _, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message, req.ShouldHoldIfBlocked = "second", false }); err != nil {
					t.Errorf("send: %v", err)
				}
			})
			w.sleep(time.Second)
		})
		w.pane.show(paneFree)
		w.run()
		w.settle()
		typing.Wait()
		w.pane.expectTyped(t, "first", "second")
	})
}

func TestHeldReply_NeverClosesAMenu_Chat_AC534603(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(paneDraft)
		w.hold("carry on")
		w.pane.show(paneQuestion)
		w.settle()
		if len(w.pane.keys) != 0 {
			t.Fatalf("delivering a held reply pressed %q in a question menu", w.pane.keys)
		}
		w.pane.expectTyped(t)
		w.expectHeld(stateWaiting)
	})
}

func TestHeldReply_WaitsWhileTheMenuCheckFails_Chat_AC534603(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("carry on")
		w.client.failMenuCheck(errors.New("plugin restarting"))
		w.settle()
		w.pane.expectTyped(t)
		w.expectHeld(stateWaiting)

		w.client.failMenuCheck(nil)
		w.pane.show(paneFree)
		w.settle()
		w.pane.expectTyped(t, "carry on")
	})
}

func TestSendChatMessage_StillDeclinesAQuestionWhenAskedToHold_Chat_AC534603(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneQuestion)
		resp, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message = "instead, do this" })
		if err != nil || !resp.GetDelivered() {
			t.Fatalf("send = %v, %v; want the question declined and the message delivered", resp, err)
		}
		if !slices.Equal(w.pane.keys, []string{"Escape"}) {
			t.Fatalf("pressed %q, want one Escape", w.pane.keys)
		}
		w.expectHeld()
	})
}

func TestHeldReplies_AfterARestart_Chat_AC534604(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneDraft)
		interrupted := w.hold("being typed")
		w.hold("still waiting")
		if isClaimed, err := w.replies.MarkDelivering(w.ctx, interrupted); err != nil || !isClaimed {
			t.Fatalf("claim: %v, %v", isClaimed, err)
		}

		w.boot()
		w.pane.show(paneFree)
		w.run()
		w.settle()
		w.pane.expectTyped(t, "still waiting")
		if held := w.expectHeld(stateUnconfirmed); held[0].GetText() != "being typed" || held[0].GetReason() != unconfirmedByStop {
			t.Fatalf("interrupted reply = %v", held[0])
		}
	})
}

func TestRunHeldReplies_StopsOnlyOnceTheTypingIsRecorded_Chat_AC534604(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(paneDraft)
		w.hold("carry on")
		w.pane.whileTyping = func() { w.sleep(time.Second) }
		w.pane.show(paneFree)
		w.sleep(heldReplyPoll + 100*time.Millisecond)
		synctest.Wait()
		w.expectHeld(stateDelivering)
		w.stop()
		w.pane.expectTyped(t, "carry on")
		w.expectHeld()
	})
}

func TestWithdrawHeldReply_GivesTheTextBackOnce_Chat_AC534605(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		id := w.hold("never mind")
		got, err := w.withdraw(id)
		if err != nil || !got.GetIsWithdrawn() || got.GetReply().GetText() != "never mind" {
			t.Fatalf("withdraw = %v, %v; want the reply back", got, err)
		}
		again, err := w.withdraw(id)
		if err != nil || again.GetIsWithdrawn() || again.GetReply() != nil {
			t.Fatalf("second withdraw = %v, %v; want nothing withdrawn", again, err)
		}
		w.pane.show(paneFree)
		w.settle()
		w.pane.expectTyped(t)
	})
}

func TestWithdrawHeldReply_RacingItsDelivery_Chat_AC534605(t *testing.T) {
	t.Run("before the first key", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			w.pane.show(paneDraft)
			id := w.hold("first")
			w.hold("second")
			w.pane.beforeClaim = sync.OnceFunc(func() {
				if got, err := w.withdraw(id); err != nil || !got.GetIsWithdrawn() {
					t.Errorf("withdraw = %v, %v; want it taken back", got, err)
				}
			})
			w.pane.show(paneFree)
			w.run()
			w.settle()
			w.pane.expectTyped(t, "second")
			w.expectHeld()
		})
	})
	t.Run("while it is typed", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			w.pane.show(paneDraft)
			id := w.hold("first")
			w.pane.whileTyping = func() {
				if got, err := w.withdraw(id); connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Errorf("withdraw = %v, %v; want it refused", got, err)
				}
			}
			w.pane.show(paneFree)
			w.run()
			w.settle()
			w.pane.expectTyped(t, "first")
			w.expectHeld()
		})
	})
}

func TestWithdrawHeldReply_RefusesAnotherSession_Chat_AC534605(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		id := w.hold("mine")
		_, err := w.srv.WithdrawHeldReply(w.ctx, connect.NewRequest(&pb.WithdrawHeldReplyRequest{AgentSessionId: "agent-1", HeldReplyId: id, SessionId: "another-session"}))
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("err = %v, want NotFound", err)
		}
		_, err = w.srv.WithdrawHeldReply(w.cloud(w.ctx, false), connect.NewRequest(&pb.WithdrawHeldReplyRequest{AgentSessionId: "agent-1", HeldReplyId: id}))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("err = %v, want PermissionDenied with cloud control off", err)
		}
		w.expectHeld(stateWaiting)
	})
}

func TestHeldReply_KeepsItsFiles_Chat_AC534606(t *testing.T) {
	attach := func(req *pb.SendChatMessageRequest) {
		req.ActingUserId, req.AttachmentUploadIds = "user-alice", []string{"up-1"}
	}
	uploads := func(w *heldWorld) *fakeChatAttachments {
		files := &fakeChatAttachments{chatID: "agent-1", uploader: "user-alice", paths: map[string]string{"up-1": attachmentPath1}}
		w.srv.chatAttachments = files
		return files
	}
	t.Run("typed with it", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			uploads(w)
			w.run()
			w.pane.show(panePermission)
			w.hold("what is this?", attach)
			held := w.expectHeld(stateWaiting)
			if files := held[0].GetAttachments(); len(files) != 1 || files[0].GetUploadId() != "up-1" || strings.Contains(files[0].GetName(), "/") {
				t.Fatalf("attachments = %v, want up-1 by name and never by path", files)
			}
			w.pane.show(paneFree)
			w.settle()
			w.pane.expectTyped(t, "'"+attachmentPath1+"' what is this?")
		})
	})
	t.Run("gone from the disk", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			files := uploads(w)
			w.run()
			w.pane.show(panePermission)
			w.hold("what is this?", attach)
			files.missing.Store(true)
			w.pane.show(paneFree)
			w.settle()
			w.pane.expectTyped(t)
			if held := w.expectHeld(stateFailed); held[0].GetReason() != failedFiles {
				t.Fatalf("reason = %q, want %q", held[0].GetReason(), failedFiles)
			}
		})
	})
	t.Run("back with a withdrawal", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			uploads(w)
			w.pane.show(panePermission)
			got, err := w.withdraw(w.hold("what is this?", attach))
			if err != nil || len(got.GetReply().GetAttachments()) != 1 {
				t.Fatalf("withdraw = %v, %v; want the file back", got, err)
			}
			w.hold("again", attach)
		})
	})
}

func TestSendChatMessage_AnUnaskedHoldRefusesAsBefore_Chat_AC534607(t *testing.T) {
	for _, blocker := range []string{panePermission, paneDraft} {
		t.Run(blocker, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.pane.show(blocker)
				resp, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message, req.ShouldHoldIfBlocked = "carry on", false })
				if connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("send = %v, %v; want FailedPrecondition", resp, err)
				}
				w.expectHeld()
			})
		})
	}
}

func TestSendChatMessage_HoldsOnlyABlockedSubmit_Chat_AC534607(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		for name, edit := range map[string]func(*pb.SendChatMessageRequest){
			"a prefill":              func(req *pb.SendChatMessageRequest) { req.Message, req.Submit = "draft", false },
			"an unknown attachment":  func(req *pb.SendChatMessageRequest) { req.Message, req.AttachmentUploadIds = "look", []string{"up-9"} },
			"another chat's message": func(req *pb.SendChatMessageRequest) { req.Message, req.AgentSessionId = "hi", "agent-9" },
		} {
			if resp, err := w.sendRequest(w.ctx, edit); err == nil {
				t.Errorf("%s was answered %v, want an error", name, resp)
			}
		}
		if _, err := w.sendRequest(w.cloud(w.ctx, false), func(req *pb.SendChatMessageRequest) { req.Message = "hi" }); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("err = %v, want PermissionDenied with cloud control off", err)
		}
		w.expectHeld()
	})
}

func TestGetChatTranscript_ListsHeldRepliesBeforeAnyTranscript_Chat_AC534608(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneDraft)
		first, second := w.hold("first"), w.hold("second")
		held := w.expectHeld(stateWaiting, stateWaiting)
		if held[0].GetId() != first || held[1].GetId() != second || held[0].GetAgentSessionId() != "agent-1" || held[0].GetText() != "first" || held[0].GetReason() == "" || !held[0].GetCreatedAt().IsValid() {
			t.Fatalf("held replies = %v", held)
		}
	})
}

func TestHeldReply_WaitsWhileItsSessionIsArchived_Chat_AC534609(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneDraft)
		w.hold("carry on")
		w.srv.displayTracker = status.NewDisplayTracker()
		w.srv.displayTracker.SetArchiving(w.sessionID, true)
		w.pane.show(paneFree)
		w.run()
		w.settle()
		w.pane.expectTyped(t)
		w.expectHeld(stateWaiting)
	})
}

func TestHeldReply_AsleepChat_Chat_AC534609(t *testing.T) {
	for name, shouldWake := range map[string]bool{"woken when asked": true, "left asleep otherwise": false} {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.pane.show(panePermission)
				w.hold("carry on", func(req *pb.SendChatMessageRequest) { req.WakeIfAsleep = shouldWake })
				_ = w.pane.KillSession(w.ctx, "chat")
				w.pane.show(paneFree)
				w.run()
				w.settle()
				if shouldWake {
					w.pane.expectTyped(t, "carry on")
					return
				}
				w.pane.expectTyped(t)
				if held := w.expectHeld(stateWaiting); held[0].GetReason() != domain.HeldReplyAsleep {
					t.Fatalf("reason = %q, want %q", held[0].GetReason(), domain.HeldReplyAsleep)
				}
			})
		})
	}
}

func TestHeldReply_GoesWithItsChat_Chat_AC534609(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("carry on", func(req *pb.SendChatMessageRequest) { req.WakeIfAsleep = true })
		if _, err := w.srv.DeleteChat(w.ctx, connect.NewRequest(&pb.DeleteChatRequest{AgentSessionId: "agent-1"})); err != nil {
			t.Fatalf("DeleteChat: %v", err)
		}
		w.pane.show(paneFree)
		w.settle()
		w.pane.expectTyped(t)
		if waiting, err := w.replies.ListWaitingChats(w.ctx); err != nil || len(waiting) != 0 {
			t.Fatalf("chats with a waiting reply = %v, %v; want none", waiting, err)
		}
	})
}

func TestHeldReply_NotTypedOnceCloudControlIsOff_Chat_AC534610(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.srv.SetHeldReplies(w.replies, func(ctx context.Context, _ string) (context.Context, error) { return ctx, domain.ErrCloudTarget })
		w.run()
		w.pane.show(panePermission)
		if _, err := w.sendRequest(w.cloud(w.ctx, true), func(req *pb.SendChatMessageRequest) { req.Message = "from the web" }); err != nil {
			t.Fatalf("send: %v", err)
		}
		w.pane.show(paneFree)
		w.settle()
		w.pane.expectTyped(t)
		if held := w.expectHeld(stateFailed); held[0].GetReason() != failedCloud {
			t.Fatalf("reason = %q, want %q", held[0].GetReason(), failedCloud)
		}
	})
}

// unlistableReplies is a queue whose list cannot be read.
type unlistableReplies struct{ heldReplyStore }

func (unlistableReplies) ListByAgentSessionID(context.Context, string) ([]domain.HeldReply, error) {
	return nil, errors.New("database is locked")
}

func TestGetChatTranscript_SaysWhetherRepliesCanBeHeld_Chat_AC534616(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		read := func() *pb.GetChatTranscriptResponse {
			resp, err := w.srv.GetChatTranscript(w.ctx, connect.NewRequest(&pb.GetChatTranscriptRequest{AgentSessionId: "agent-1"}))
			if err != nil {
				t.Fatalf("GetChatTranscript: %v", err)
			}
			return resp.Msg
		}
		if got := read(); got.GetExists() || !got.GetCanHoldReplies() {
			t.Fatalf("transcript = %v, want no transcript yet and can_hold_replies", got)
		}
		w.pane.show(panePermission)
		w.hold("first")
		w.keep(unlistableReplies{w.replies})
		if got := read(); got.GetCanHoldReplies() || len(got.GetHeldReplies()) != 0 {
			t.Fatalf("transcript = %v, want no claim about replies that could not be read", got)
		}
		w.srv.heldReplies.store = nil
		if read().GetCanHoldReplies() {
			t.Fatal("a daemon that holds nothing says it can hold replies")
		}
	})
}
