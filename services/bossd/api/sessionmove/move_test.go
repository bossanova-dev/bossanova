package sessionmove

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/plugin/userturn"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

// oneKey is the content key all of a person's computers hold.
type oneKey struct{}

var userRef = contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}

func (oneKey) UserSealingKey() ([]byte, contentkey.KeyRef, bool, bool) {
	return make([]byte, contentkey.KeySize), userRef, false, true
}

func (oneKey) Key(ref contentkey.KeyRef) ([]byte, bool) {
	return make([]byte, contentkey.KeySize), ref == userRef
}

// cloud carries messages between computers, as bosso does.
type cloud struct {
	t         *testing.T
	computers map[string]*Mover
	// lose drops this many answers after the other side has done as asked.
	lose int
}

func (c *cloud) RelayPeerMessage(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	if msg.GetRequest() != nil || msg.GetSentAt() != nil || msg.GetSealedBody() == nil {
		c.t.Error("the cloud can read a message")
	}
	to := c.computers[msg.GetToDaemonId()]
	if to == nil {
		return nil, errors.New("not connected")
	}
	answer, err := to.Answer(ctx, proto.CloneOf(msg))
	if c.lose > 0 {
		c.lose--
		return nil, errors.New("the answer was lost")
	}
	return answer, err
}

// computer is one of the person's, with a clone and a database of its own.
type computer struct {
	*Mover
	t       *testing.T
	db      *sql.DB
	repo    *models.Repo
	working []string
	refusal string
	// agentRefusal is why agents cannot run here.
	agentRefusal string
	told         []string
	standby      Standby
	// memory is where the agent keeps its conversations.
	memory string
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newComputer(t *testing.T, c *cloud, name, origin string) *computer {
	t.Helper()
	base := t.TempDir()
	clone := filepath.Join(base, "clone")
	git(t, base, "clone", "-q", origin, clone)
	git(t, clone, "config", "user.name", "Test")
	git(t, clone, "config", "user.email", "test@example.com")
	database := dbtest.New(t)
	repo, err := db.NewRepoStore(database).Create(t.Context(), db.CreateRepoParams{
		DisplayName: "acme", LocalPath: clone, OriginURL: "https://github.com/acme/app.git", DefaultBaseBranch: "main",
		WorktreeBaseDir: filepath.Join(base, "worktrees"),
	})
	if err != nil {
		t.Fatal(err)
	}
	out := &computer{t: t, db: database, repo: repo, memory: filepath.Join(base, "memory")}
	life, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	out.Mover = New(life, Config{
		Peer: &Peer{DaemonID: name, Keys: oneKey{}, Relay: c}, Host: out, Agents: agents{out},
		Moves: db.NewSessionMoveStore(database), Rows: db.NewSessionRowStore(database),
		Sessions: db.NewSessionStore(database), Repos: db.NewRepoStore(database),
		Chats: db.NewAgentChatStore(database), Handovers: db.NewChatHandoverStore(database),
		Worktrees: gitpkg.NewManager(zerolog.Nop()), Dir: filepath.Join(base, "moves"),
		ComputerName: domain.NewComputerName(name), HasXcode: func() bool { return false }, Logger: zerolog.Nop(),
		Standby: func() Standby { return out.standby },
	})
	out.pause = func(ctx context.Context, _ time.Duration) error { return pause(ctx, time.Millisecond) }
	t.Cleanup(func() { stop(); out.Wait() })
	c.computers[name] = out.Mover
	return out
}

func (c *computer) Refusal(context.Context, *models.Session) string { return c.refusal }
func (c *computer) WorkingChats(context.Context, string) []string   { return c.working }
func (c *computer) Stop(context.Context, *models.Session) error     { return nil }
func (c *computer) Changed(context.Context, string)                 {}
func (c *computer) Arrived(context.Context, string)                 {}
func (c *computer) Tell(_ context.Context, chat, text string) bool {
	c.told = append(c.told, chat+": "+text)
	return true
}
func (c *computer) Remove(ctx context.Context, sess *models.Session) error {
	if sess.IsQuickChat {
		return db.NewSessionStore(c.db).Delete(ctx, sess.ID)
	}
	if err := c.Worktrees.Archive(ctx, c.repo.DisplayName, c.repo.WorktreeBaseDir, sess.WorktreePath); err != nil {
		return err
	}
	return db.NewSessionStore(c.db).Delete(ctx, sess.ID)
}

// agents keeps a conversation as one file named after it.
type agents struct{ c *computer }

func (a agents) Export(_ context.Context, _ string, req *pb.ExportConversationRequest) ([]*pb.ConversationFile, error) {
	path := filepath.Join(a.c.memory, req.GetAgentSessionId())
	if _, err := os.Stat(path); err != nil {
		return nil, nil //nolint:nilerr // It said nothing yet.
	}
	return []*pb.ConversationFile{{Name: "talk", Path: path}}, nil
}

func (a agents) Import(_ context.Context, _ string, req *pb.ImportConversationRequest) (bool, error) {
	talk, err := os.ReadFile(filepath.Join(req.GetDirectory(), "talk"))
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(a.c.memory, 0o700); err != nil {
		return false, err
	}
	return true, os.WriteFile(filepath.Join(a.c.memory, req.GetAgentSessionId()), talk, 0o600)
}

func (a agents) Refusal(context.Context, string) string { return a.c.agentRefusal }

// twoComputers has a session with unpushed and uncommitted work on the macbook.
func twoComputers(t *testing.T) (c *cloud, macbook, buildBox *computer, sess *models.Session) {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", origin)
	c = &cloud{t: t, computers: map[string]*Mover{}}
	macbook = newComputer(t, c, "macbook", origin)
	clone := macbook.repo.LocalPath
	git(t, clone, "checkout", "-q", "-B", "main")
	write(t, filepath.Join(clone, "app.txt"), "one\n")
	git(t, clone, "add", ".")
	git(t, clone, "commit", "-qm", "start")
	git(t, clone, "push", "-q", "origin", "main")
	buildBox = newComputer(t, c, "build-box", origin)

	worktree := filepath.Join(macbook.repo.WorktreeBaseDir, "acme", "dark-mode")
	git(t, clone, "worktree", "add", "-q", "-b", "dark-mode", worktree)
	write(t, filepath.Join(worktree, "app.txt"), "two\n")
	git(t, worktree, "commit", "-qam", "not pushed")
	write(t, filepath.Join(worktree, "new.txt"), "not committed\n")
	sess, err := db.NewSessionStore(macbook.db).Create(t.Context(), db.CreateSessionParams{
		RepoID: macbook.repo.ID, Title: "Dark mode", WorktreePath: worktree, BranchName: "dark-mode", BaseBranch: "main", AgentName: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.NewAgentChatStore(macbook.db).Create(t.Context(), db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "chat", AgentName: "claude"}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(macbook.memory, "chat"), strings.Repeat("we talked\n", 100_000))
	macbook.working = []string{"chat"}
	return c, macbook, buildBox, sess
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (c *computer) read(path ...string) string {
	c.t.Helper()
	got, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		c.t.Error(err)
	}
	return string(got)
}

func (c *computer) session(id string) *models.Session {
	sess, err := db.NewSessionStore(c.db).Get(context.WithoutCancel(c.t.Context()), id)
	if err != nil {
		return nil
	}
	return sess
}

func TestASessionMovesThereAndBack_Sessions_AC561001(t *testing.T) {
	cloud, macbook, buildBox, sess := twoComputers(t)
	cloud.lose = 0
	if err := macbook.Start(t.Context(), sess, "build-box"); err != nil {
		t.Fatal(err)
	}
	macbook.Wait()
	buildBox.Wait()

	if macbook.session(sess.ID) != nil {
		t.Error("the session is still on the macbook")
	}
	there := buildBox.session(sess.ID)
	if there == nil {
		t.Fatalf("no session on the build box: %+v", macbook.Move(t.Context(), sess.ID))
	}
	if there.Title != "Dark mode" || there.WorktreePath == sess.WorktreePath || there.BranchName != "dark-mode" {
		t.Errorf("session = %+v", there)
	}
	if got := buildBox.read(there.WorktreePath, "app.txt") + buildBox.read(there.WorktreePath, "new.txt"); got != "two\nnot committed\n" {
		t.Errorf("files = %q", got)
	}
	if got := git(t, there.WorktreePath, "status", "--porcelain"); got != "?? new.txt" {
		t.Errorf("status = %q", got)
	}
	if got := buildBox.read(buildBox.memory, "chat"); len(got) != 1_000_000 {
		t.Errorf("the conversation has %d bytes", len(got))
	}
	if len(buildBox.told) != 1 || !strings.HasPrefix(buildBox.told[0], "chat: This session has moved from macbook to build-box") ||
		!strings.Contains(buildBox.told[0], there.WorktreePath) || !strings.Contains(buildBox.told[0], "ask first") {
		t.Errorf("told = %q", buildBox.told)
	}
	if event := userturn.Classify(strings.TrimPrefix(buildBox.told[0], "chat: ")).Event; event.Text != "Moved from macbook to build-box" {
		t.Errorf("a conversation shows %+v", event)
	}
	if move := buildBox.Move(t.Context(), sess.ID); move.State != domain.SessionArrived || move.PeerName != "macbook" || move.Manifest != nil {
		t.Errorf("move = %+v", move)
	}

	// And home again, with what was done there.
	git(t, there.WorktreePath, "commit", "-q", "--allow-empty", "-m", "done there")
	if err := buildBox.Start(t.Context(), there, "macbook"); err != nil {
		t.Fatal(err)
	}
	buildBox.Wait()
	macbook.Wait()
	back := macbook.session(sess.ID)
	if back == nil || buildBox.session(sess.ID) != nil {
		t.Fatalf("it did not come back: %+v", buildBox.Move(t.Context(), sess.ID))
	}
	if got := git(t, back.WorktreePath, "log", "-1", "--format=%s"); got != "done there" {
		t.Errorf("last commit = %q", got)
	}
}

func TestAQuickChatMovesWithoutItsFiles_Sessions_AC573201(t *testing.T) {
	_, macbook, buildBox, _ := twoComputers(t)
	isQuick, none := true, ""
	sessions := db.NewSessionStore(macbook.db)
	made, err := sessions.Create(t.Context(), db.CreateSessionParams{
		RepoID: macbook.repo.ID, Title: "Plans", WorktreePath: macbook.repo.LocalPath, BaseBranch: "main", AgentName: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Update(t.Context(), made.ID, db.UpdateSessionParams{IsQuickChat: &isQuick, BranchName: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.NewAgentChatStore(macbook.db).Create(t.Context(), db.CreateAgentChatParams{SessionID: made.ID, AgentSessionID: "plans", AgentName: "claude"}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(macbook.memory, "plans"), "we planned\n")
	macbook.working = []string{"plans"}
	// Each computer has files of its own in the folder, and a quick chat in it.
	write(t, filepath.Join(macbook.repo.LocalPath, "mine.txt"), "macbook\n")
	write(t, filepath.Join(buildBox.repo.LocalPath, "mine.txt"), "build box\n")
	other, err := db.NewSessionStore(buildBox.db).Create(t.Context(), db.CreateSessionParams{RepoID: buildBox.repo.ID, Title: "Other", WorktreePath: buildBox.repo.LocalPath, AgentName: "claude"})
	if err != nil {
		t.Fatal(err)
	}

	sess := macbook.session(made.ID)
	if err := macbook.begunBySleep(sess); err == nil {
		t.Error("it left although nobody asked")
	}
	if err := macbook.Start(t.Context(), sess, "build-box"); err != nil {
		t.Fatal(err)
	}
	macbook.Wait()
	buildBox.Wait()
	there := buildBox.session(sess.ID)
	if there == nil || macbook.session(sess.ID) != nil {
		t.Fatalf("it is not on the build box alone: %+v", macbook.Move(t.Context(), sess.ID))
	}
	if there.WorktreePath != buildBox.repo.LocalPath || there.BranchName != "" || !there.IsQuickChat || there.WorktreeCreatedAt != nil || buildBox.session(other.ID) == nil {
		t.Errorf("session = %+v", there)
	}
	if got := buildBox.read(buildBox.memory, "plans"); got != "we planned\n" {
		t.Errorf("conversation = %q", got)
	}
	for c, want := range map[*computer]string{macbook: "macbook\n", buildBox: "build box\n"} {
		if got := c.read(c.repo.LocalPath, "mine.txt"); got != want {
			t.Errorf("a file in the folder is %q, want %q", got, want)
		}
	}
	if len(buildBox.told) != 1 || !strings.Contains(buildBox.told[0], "did not push stayed behind") || !strings.Contains(buildBox.told[0], there.WorktreePath) ||
		userturn.Classify(strings.TrimPrefix(buildBox.told[0], "plans: ")).Event.Text != "Moved from macbook to build-box" {
		t.Errorf("told = %q", buildBox.told)
	}
}

// begunBySleep starts a move as a computer that goes to sleep does.
func (c *computer) begunBySleep(sess *models.Session) error {
	asleep, wake := context.WithCancel(c.life)
	defer wake()
	return c.startSending(c.t.Context(), sess, "build-box", asleep, func() {})
}

// Two computers of one name have a number, which the cloud gives them.
func TestAMoveUsesTheNamesOfTheCloud_DaemonLifecycle_AC573001(t *testing.T) {
	cloud, macbook, buildBox, sess := twoComputers(t)
	cloud.lose = 0
	macbook.ComputerName, buildBox.ComputerName = domain.NewComputerName("studio"), domain.NewComputerName("studio")
	buildBox.ComputerName.Learn("studio 2")
	if name, _, err := macbook.Check(t.Context(), "build-box", []*models.Session{sess}); err != nil || name != "studio 2" {
		t.Errorf("checked with %q, %v", name, err)
	}
	if err := macbook.Start(t.Context(), sess, "build-box"); err != nil {
		t.Fatal(err)
	}
	macbook.Wait()
	buildBox.Wait()
	if move := macbook.Move(t.Context(), sess.ID); move == nil || move.PeerName != "studio 2" {
		t.Errorf("the macbook sent it to %+v", move)
	}
	if move := buildBox.Move(t.Context(), sess.ID); move == nil || move.PeerName != "studio" {
		t.Errorf("the build box got it from %+v", move)
	}
	if len(buildBox.told) != 1 || !strings.Contains(buildBox.told[0], "moved from studio to studio 2") {
		t.Errorf("told = %q", buildBox.told)
	}
}

func TestALostAnswerNeverLeavesTwo_Sessions_AC561002(t *testing.T) {
	cloud, macbook, buildBox, sess := twoComputers(t)
	move := domain.SessionMove{SessionID: sess.ID, State: domain.SessionMoving, PeerDaemonID: "build-box", PeerName: "build-box"}
	if err := macbook.deliver(t.Context(), move); err != nil {
		t.Fatal(err)
	}
	// The build box goes on, and the macbook does not hear of it, then restarts.
	cloud.lose = 1
	ctx, cancel := context.WithCancel(t.Context())
	macbook.pause = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
	move.State = domain.SessionHandingOver
	macbook.save(t.Context(), move)
	macbook.handOver(ctx, move)
	if buildBox.session(sess.ID) == nil || !macbook.Move(t.Context(), sess.ID).IsLeaving() {
		t.Fatal("the session may run in two places")
	}
	macbook.Resume(t.Context())
	macbook.Wait()
	if macbook.session(sess.ID) != nil {
		t.Error("the session is still on the macbook")
	}
}

func TestASessionStaysWhenItCannotGo_Sessions_AC561003(t *testing.T) {
	refusal := func(err error) string {
		var refused *Refusal
		if !errors.As(err, &refused) {
			t.Fatalf("err = %v, want a refusal", err)
		}
		return refused.Reason
	}
	_, macbook, buildBox, sess := twoComputers(t)
	buildBox.agentRefusal = "isn't signed in to Claude Code"
	if got := refusal(macbook.Start(t.Context(), sess, "build-box")); got != "build-box isn't signed in to Claude Code." {
		t.Errorf("refusal = %q", got)
	}
	buildBox.agentRefusal = ""

	// Another branch of that name is found only once the copy is being made.
	git(t, buildBox.repo.LocalPath, "checkout", "-q", "-b", "dark-mode")
	git(t, buildBox.repo.LocalPath, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "someone else's")
	if err := macbook.Start(t.Context(), sess, "build-box"); err != nil {
		t.Fatal(err)
	}
	macbook.Wait()
	buildBox.Wait()
	move := macbook.Move(t.Context(), sess.ID)
	if move.State != domain.SessionMoveFailed || move.IsLeaving() || move.Error != "The other computer already has a branch of this name with different commits." {
		t.Errorf("move = %+v", move)
	}
	if macbook.session(sess.ID) == nil || buildBox.session(sess.ID) != nil {
		t.Error("the session is not on the macbook alone")
	}
	if len(macbook.told) != 1 || !strings.Contains(macbook.told[0], "That did not work, so go on here") {
		t.Errorf("told = %q", macbook.told)
	}
	entries, err := os.ReadDir(filepath.Join(buildBox.Dir, "in"))
	if err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == sess.ID }) {
		t.Errorf("left on the build box: %v, %v", entries, err)
	}
}

func TestAMessageOnlyOpensForWhomItIsMeant_Sessions_AC561004(t *testing.T) {
	cloud := &cloud{t: t, computers: map[string]*Mover{}}
	macbook := &Peer{DaemonID: "macbook", Keys: oneKey{}, Relay: cloud}
	sealed, err := macbook.seal(&pb.PeerMessage{FromDaemonId: "macbook", ToDaemonId: "build-box", MessageId: "1", Request: &pb.PeerRequest{}})
	if err != nil {
		t.Fatal(err)
	}
	answer := func(p *Peer, msg *pb.PeerMessage) error {
		_, err := p.Answer(t.Context(), proto.CloneOf(msg), func(context.Context, string, *pb.PeerRequest) *pb.PeerAnswer { return &pb.PeerAnswer{} })
		return err
	}
	buildBox := &Peer{DaemonID: "build-box", Keys: oneKey{}}
	if err := answer(buildBox, sealed); err != nil {
		t.Errorf("the one it is for: %v", err)
	}
	if err := answer(buildBox, sealed); err == nil {
		t.Error("a repeated message was taken")
	}
	if err := answer(&Peer{DaemonID: "laptop", Keys: oneKey{}}, sealed); err == nil {
		t.Error("another computer took it")
	}
	late := &Peer{DaemonID: "build-box", Keys: oneKey{}, now: func() time.Time { return time.Now().Add(time.Hour) }}
	if err := answer(late, sealed); err == nil {
		t.Error("an old message was taken")
	}
	changed := proto.CloneOf(sealed)
	changed.FromDaemonId = "laptop"
	if err := answer(&Peer{DaemonID: "build-box", Keys: oneKey{}}, changed); err == nil {
		t.Error("a message with a changed sender was taken")
	}
}
