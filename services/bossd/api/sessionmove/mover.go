package sessionmove

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// sendLimit bounds everything before the hand-over; the other computer's
	// setup script takes most of it.
	sendLimit = 45 * time.Minute
	// handOverLimit is how long a computer that was told to go on may stay
	// silent before the session goes on here after all.
	handOverLimit = 24 * time.Hour
	// readyLimit is how long a prepared session waits for the word to go on. It
	// is longer than handOverLimit, so the word never finds it forgotten.
	readyLimit = 2 * handOverLimit
	// cleanUpLimit bounds putting things back, which outlives what failed.
	cleanUpLimit = 2 * time.Minute
)

// ErrUnsupported means the agent keeps its conversations in a way that cannot
// be carried to another computer yet.
var ErrUnsupported = errors.New("the agent's conversations can't be moved")

// Refusal is why a session has to stay, as a sentence for a person. It passes
// through the cloud in the clear, so it names no file, branch or repository.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

type moveStore interface {
	Upsert(ctx context.Context, m domain.SessionMove) error
	Get(ctx context.Context, sessionID string) (*domain.SessionMove, error)
	List(ctx context.Context) ([]domain.SessionMove, error)
	Delete(ctx context.Context, sessionID string) error
}

type rowStore interface {
	Get(ctx context.Context, sessionID string) ([]byte, error)
	Create(ctx context.Context, sessionID string, encoded []byte, place domain.SessionPlace) error
}

type sessionStore interface {
	Get(ctx context.Context, id string) (*models.Session, error)
	ListActive(ctx context.Context, repoID string) ([]*models.Session, error)
}

type repoStore interface {
	Get(ctx context.Context, id string) (*models.Repo, error)
	List(ctx context.Context) ([]*models.Repo, error)
}

type chatStore interface {
	ListBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error)
}

type handoverStore interface {
	List(ctx context.Context, chatID string) ([]domain.ChatHandover, error)
}

type worktrees interface {
	PackWork(ctx context.Context, q domain.UnsavedWorkQuery, session, bundle string) (domain.PackedWork, error)
	UnpackWork(ctx context.Context, repoPath, defaultBranch, branch, session, bundle string, work domain.PackedWork) error
	MovedWorktreePath(repo *models.Repo, branch string) (string, error)
	OpenMoved(ctx context.Context, repo *models.Repo, path, branch, uncommitted string) (setupErr, err error)
	RefreshMoved(ctx context.Context, repo *models.Repo, path, branch, session, bundle string, from, to domain.PackedWork) error
	Archive(ctx context.Context, repoName, worktreeBaseDir, worktreePath string) error
	ChangedFiles(ctx context.Context, worktreePath, branch, base string) (changed, uncommitted []string, err error)
}

// Agents reads and writes the agents' own records of their chats. Both return
// ErrUnsupported for an agent that keeps none that can be moved.
type Agents interface {
	Export(ctx context.Context, agentName string, req *pb.ExportConversationRequest) ([]*pb.ConversationFile, error)
	Import(ctx context.Context, agentName string, req *pb.ImportConversationRequest) (bool, error)
	// Refusal is why the agent cannot run on this computer, as in "isn't signed
	// in to Codex"; "" when it can.
	Refusal(ctx context.Context, agentName string) string
}

// Host is what a move needs of the daemon it runs in.
type Host interface {
	// Refusal is why the session has to stay for what is going on in it, as a
	// sentence; "" when it can go.
	Refusal(ctx context.Context, sess *models.Session) string
	// WorkingChats are the chats whose agents are at work.
	WorkingChats(ctx context.Context, sessionID string) []string
	// Stop ends everything that runs in the session.
	Stop(ctx context.Context, sess *models.Session) error
	// Remove deletes the session here, which now lives elsewhere.
	Remove(ctx context.Context, sess *models.Session) error
	// Changed tells every client how the session is now.
	Changed(ctx context.Context, sessionID string)
	// Arrived tells every client of a session that is new here.
	Arrived(ctx context.Context, sessionID string)
	// Tell gives a chat's agent a message, starting it if need be.
	Tell(ctx context.Context, chatID, text string) bool
}

// Config is what a Mover works with.
type Config struct {
	Peer      *Peer
	Host      Host
	Agents    Agents
	Moves     moveStore
	Rows      rowStore
	Sessions  sessionStore
	Repos     repoStore
	Chats     chatStore
	Handovers handoverStore
	Worktrees worktrees
	// Dir holds files on their way in and out.
	Dir string
	// ComputerName is what this computer is called.
	ComputerName *domain.ComputerName
	HasXcode     func() bool
	// Standby is what the person chose for when this computer sleeps.
	Standby func() Standby
	Logger  zerolog.Logger
}

// Mover sends this computer's sessions to the person's other ones, and takes
// theirs.
type Mover struct {
	Config
	// life ends when the daemon stops. A move cut short by that is picked up by
	// Resume.
	life context.Context

	mu   sync.Mutex
	busy map[string]bool
	work sync.WaitGroup
	// copies are the sessions a copy of which is kept on another computer.
	copies map[string]*keptCopy
	// homeAt is when it is worth trying again to send a session home. Only Run's
	// goroutine uses it.
	homeAt map[string]time.Time
	// wake ends what only a sleeping computer does; nil while it is awake.
	wake context.CancelFunc

	// pause is replaced in tests.
	pause func(ctx context.Context, d time.Duration) error
}

// New returns a Mover whose work ends with life.
func New(life context.Context, cfg Config) *Mover {
	// What a killed daemon was packing. Nothing here is packing yet.
	left, _ := filepath.Glob(filepath.Join(cfg.Dir, outPrefix+"*"))
	for _, dir := range left {
		_ = os.RemoveAll(dir)
	}
	return &Mover{Config: cfg, life: life, busy: map[string]bool{}, copies: map[string]*keptCopy{}, homeAt: map[string]time.Time{}, pause: pause}
}

func (m *Mover) name() string { return m.ComputerName.String() }

// Wait returns once everything that was started has ended.
func (m *Mover) Wait() { m.work.Wait() }

// Answer is what this computer says to a message from another one.
func (m *Mover) Answer(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	// The message came as a cloud command, which may touch no session. This one is
	// allowed by its seal, which only the person's own computers can make.
	return m.Peer.Answer(domain.WithoutCloudTarget(ctx), msg, m.handle)
}

// Move is the session's last move, nil when it never moved.
func (m *Mover) Move(ctx context.Context, sessionID string) *domain.SessionMove {
	move, err := m.Moves.Get(ctx, sessionID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			m.Logger.Warn().Err(err).Str("session", sessionID).Msg("read a session's move failed")
		}
		return nil
	}
	return move
}

// Resume goes on with what the daemon's end cut short. Call it once at start.
func (m *Mover) Resume(ctx context.Context) {
	moves, err := m.Moves.List(ctx)
	if err != nil {
		m.Logger.Warn().Err(err).Msg("read the sessions that were moving failed")
		return
	}
	for _, move := range moves {
		m.start(move.SessionID, func(ctx context.Context) { m.resume(ctx, move) })
	}
}

func (m *Mover) resume(ctx context.Context, move domain.SessionMove) {
	switch move.State {
	case domain.SessionMoving:
		m.turnBack(ctx, move, &Refusal{Reason: m.name() + " restarted Bossanova before the session was ready to go."})
	case domain.SessionHandingOver:
		m.handOver(ctx, move)
	case domain.SessionGone:
		m.remove(ctx, move)
	case domain.SessionPreparing:
		// The other computer asks again, and starts over.
		m.forget(ctx, move)
	case domain.SessionReady:
		if time.Since(move.UpdatedAt) > readyLimit {
			m.forget(ctx, move)
		}
	case domain.SessionArrived:
		m.tellArrived(ctx, move)
	case domain.SessionMoveFailed, domain.SessionUnprepared:
	}
}

// start runs work for a session in the background, unless something is being
// done for it already.
func (m *Mover) start(sessionID string, work func(ctx context.Context)) {
	if m.claim(sessionID) {
		m.run(sessionID, work)
	}
}

// run does the same for a session that is claimed already, and releases it.
func (m *Mover) run(sessionID string, work func(ctx context.Context)) {
	m.work.Go(func() {
		defer m.release(sessionID)
		work(m.life)
	})
}

func (m *Mover) claim(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[sessionID] {
		return false
	}
	m.busy[sessionID] = true
	return true
}

func (m *Mover) release(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, sessionID)
}

func (m *Mover) save(ctx context.Context, move domain.SessionMove) {
	if err := m.Moves.Upsert(ctx, move); err != nil {
		m.Logger.Error().Err(err).Str("session", move.SessionID).Str("state", string(move.State)).Msg("save a session's move failed")
	}
}

// outPrefix starts the folder a session is packed in on its way out.
const outPrefix = "out-"

// scratch is where a session's files are on their way in.
func (m *Mover) scratch(sessionID string) string { return filepath.Join(m.Dir, "in", sessionID) }

func (m *Mover) clearScratch(sessionID string) {
	if err := os.RemoveAll(m.scratch(sessionID)); err != nil {
		m.Logger.Warn().Err(err).Str("session", sessionID).Msg("remove the files of a move failed")
	}
}

// reasonFor turns err into a sentence for a person, and says less about one
// that was not written for them.
func reasonFor(err error, otherwise string) string {
	var cannot *domain.CannotMoveError
	if errors.As(err, &cannot) {
		return sentence(cannot.Reason)
	}
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.Reason
	}
	if errors.Is(err, ErrNoKey) {
		return sentence(ErrNoKey.Error())
	}
	return otherwise
}

func sentence(clause string) string {
	first, size := utf8.DecodeRuneInString(clause)
	return string(unicode.ToUpper(first)) + strings.TrimSuffix(clause[size:], ".") + "."
}

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func refusef(format string, args ...any) error {
	return &Refusal{Reason: fmt.Sprintf(format, args...)}
}

// IsLeaving reports whether the session must not be used here now.
func (m *Mover) IsLeaving(ctx context.Context, sessionID string) bool {
	return m.Move(ctx, sessionID).IsLeaving()
}

// HasLeft reports whether another computer speaks for the session.
func (m *Mover) HasLeft(ctx context.Context, sessionID string) bool {
	return m.Move(ctx, sessionID).HasLeft()
}

// HoldsWorktree reports a worktree made for a session that has not arrived.
func (m *Mover) HoldsWorktree(ctx context.Context, path string) bool {
	moves, err := m.Moves.List(ctx)
	if err != nil {
		return true // Not known, so nothing may remove it.
	}
	return slices.ContainsFunc(moves, func(move domain.SessionMove) bool {
		return move.WorktreePath == path && (move.State == domain.SessionPreparing || move.State == domain.SessionReady)
	})
}
