package domain

import "time"

// SessionMoveState is how far a session's move between two computers of one
// person is, as this one sees it.
type SessionMoveState string

const (
	// SessionMoving means the session is stopped and on its way out. It can
	// still turn back.
	SessionMoving SessionMoveState = "moving"
	// SessionHandingOver means the other computer was, or may have been, told
	// to go on: nothing here may run the session again until it says no.
	SessionHandingOver SessionMoveState = "handing_over"
	// SessionGone means the session is on the other computer.
	SessionGone SessionMoveState = "gone"
	// SessionMoveFailed means it could not be moved and goes on here.
	SessionMoveFailed SessionMoveState = "failed"

	// SessionPreparing means a session from another computer is being set up.
	SessionPreparing SessionMoveState = "preparing"
	// SessionReady means it is set up and waits for the other computer's word.
	SessionReady SessionMoveState = "ready"
	// SessionUnprepared means it could not be set up here.
	SessionUnprepared SessionMoveState = "unprepared"
	// SessionArrived means it came here and is a session like any other.
	SessionArrived SessionMoveState = "arrived"
)

// SessionMove is the last move of a session to or from another computer.
type SessionMove struct {
	SessionID string
	State     SessionMoveState
	// PeerDaemonID and PeerName are the other computer.
	PeerDaemonID, PeerName string
	// Error is why it failed, for a person. It names no file, branch or
	// repository.
	Error string
	// WorkingChats were at work when the session was stopped here.
	WorkingChats []string
	// Manifest is what the other computer sent, and WorktreePath where the
	// session was set up, until it has arrived.
	Manifest     []byte
	WorktreePath string
	// IsBySleep means the session left its computer because that went to sleep.
	IsBySleep bool
	// ShouldReturn means the other computer wants it back once its agent pauses.
	ShouldReturn bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// IsLeaving reports whether the session must not be used here now.
func (m *SessionMove) IsLeaving() bool {
	return m != nil && (m.State == SessionMoving || m.HasLeft())
}

// HasLeft reports whether the other computer speaks for the session from now on.
func (m *SessionMove) HasLeft() bool {
	return m != nil && (m.State == SessionHandingOver || m.State == SessionGone)
}

// SessionPlace is where a moved session is on this computer.
type SessionPlace struct {
	RepoID, WorktreePath string
	// IsRepoFolder means that WorktreePath is the repository's own folder, which
	// was not made for the session and must outlive it.
	IsRepoFolder bool
	// SetupError is why the setup script failed, "" when it did not.
	SetupError string
}

// CannotMoveError is why a worktree's work cannot go to another computer yet,
// in words for the person who asked. They pass through the cloud in the clear, so
// they name no file or branch.
type CannotMoveError struct{ Reason string }

func (e *CannotMoveError) Error() string { return e.Reason }

// PackedWork names a worktree's work as commits.
type PackedWork struct {
	// Head is the branch's tip.
	Head string
	// Uncommitted is a commit on top of Head holding the uncommitted files,
	// including ones git ignores that nothing would make again. "" when none.
	Uncommitted string
	// StackStart is where a stacked branch's own work starts. "" when it is not
	// stacked.
	StackStart string
	// HasBundle says commits had to be written to the file: all those that are
	// not on origin's default branch, as other branches may be gone or
	// rewritten by the time the file is read.
	HasBundle bool
}

// Tip is the commit that holds all of it.
func (w PackedWork) Tip() string {
	if w.Uncommitted != "" {
		return w.Uncommitted
	}
	return w.Head
}
