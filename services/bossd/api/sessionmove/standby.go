package sessionmove

import (
	"context"
	"errors"
	"sync"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	lookEvery = 15 * time.Second
	// copyEvery is how old a working session's copy may be.
	copyEvery = time.Minute
	// maxCopyBytes bounds what is sent again and again.
	maxCopyBytes = 256 << 20
	// tryAgainAfter keeps from asking all the time for what was refused.
	tryAgainAfter = 5 * time.Minute
	// sleepLimit is how long a computer is kept from sleeping. macOS allows 30
	// seconds.
	sleepLimit = 25 * time.Second
)

// Standby is what a person chose for when this computer sleeps.
type Standby struct {
	// DaemonID is the computer where working sessions go on; "" for none.
	DaemonID string
	// ShouldKeepCopy sends them there as they go.
	ShouldKeepCopy bool
	// ShouldComeBack takes them back when this computer wakes.
	ShouldComeBack bool
}

// keptCopy is a session's copy on another computer, as this one knows it.
type keptCopy struct {
	peer, id string
	// nextAt is when it is worth looking again.
	nextAt time.Time
	// cancel stops sending it; nil while nothing is being sent.
	cancel context.CancelFunc
}

// Run keeps copies of working sessions on the computer they would go on on,
// and takes sessions home, until ctx ends.
func (m *Mover) Run(ctx context.Context) {
	ticker := time.NewTicker(lookEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.look(ctx)
		}
	}
}

func (m *Mover) look(ctx context.Context) {
	moves, err := m.Moves.List(ctx)
	if err != nil {
		m.Logger.Warn().Err(err).Msg("read the sessions that moved failed")
		return
	}
	for _, move := range moves {
		if move.State == domain.SessionReady && time.Since(move.UpdatedAt) > readyLimit {
			m.start(move.SessionID, func(ctx context.Context) { m.resume(ctx, move) })
		}
	}
	m.sendHome(ctx, moves)
	if m.isAsleep() {
		return
	}
	m.askBack(ctx)
	m.keepCopies(ctx)
}

// claimFromCopy claims a session, ending the sending of its copy first.
func (m *Mover) claimFromCopy(ctx context.Context, sessionID string) bool {
	for !m.claim(sessionID) {
		m.mu.Lock()
		kept := m.copies[sessionID]
		isCopying := kept != nil && kept.cancel != nil
		if isCopying {
			kept.cancel()
		}
		m.mu.Unlock()
		if !isCopying || m.pause(ctx, 20*time.Millisecond) != nil {
			return false
		}
	}
	return true
}

// working lists the sessions that have an agent at work.
func (m *Mover) working(ctx context.Context) []*models.Session {
	sessions, err := m.Sessions.ListActive(ctx, "")
	if err != nil {
		m.Logger.Warn().Err(err).Msg("list the sessions at work failed")
		return nil
	}
	var out []*models.Session
	for _, sess := range sessions {
		if len(m.Host.WorkingChats(ctx, sess.ID)) > 0 && !m.Move(ctx, sess.ID).IsLeaving() {
			out = append(out, sess)
		}
	}
	return out
}

func (m *Mover) keepCopies(ctx context.Context) {
	standby := m.Standby()
	if !standby.ShouldKeepCopy {
		standby.DaemonID = ""
	}
	m.dropCopies(ctx, standby.DaemonID)
	if standby.DaemonID == "" || standby.DaemonID == m.Peer.DaemonID {
		return
	}
	for _, sess := range m.working(ctx) {
		sending, cancel := context.WithTimeout(m.life, sendLimit)
		if !m.beginCopy(sess.ID, standby.DaemonID, cancel) {
			cancel()
			continue
		}
		m.run(sess.ID, func(ctx context.Context) {
			defer cancel()
			id, err := m.copyTo(ctx, sending, sess, standby.DaemonID)
			m.endCopy(sess.ID, id, err)
		})
	}
}

// dropCopies forgets the copies on other computers than peer, and those of
// sessions that are not here any more.
func (m *Mover) dropCopies(ctx context.Context, peer string) {
	m.mu.Lock()
	kept := map[string]string{}
	for sessionID, one := range m.copies {
		if one.cancel == nil {
			kept[sessionID] = one.peer
		}
	}
	m.mu.Unlock()
	for sessionID, at := range kept {
		sess, err := m.Sessions.Get(ctx, sessionID)
		isGone := errors.Is(err, domain.ErrNotFound)
		if err != nil && !isGone || !isGone && sess.ArchivedAt == nil && at == peer {
			continue
		}
		m.mu.Lock()
		delete(m.copies, sessionID)
		m.mu.Unlock()
		// One that went is that computer's session now, which this does not touch.
		m.start(sessionID, func(ctx context.Context) {
			m.drop(ctx, domain.SessionMove{SessionID: sessionID, PeerDaemonID: at})
		})
	}
}

func (m *Mover) beginCopy(sessionID, peer string, cancel context.CancelFunc) bool {
	if !m.claim(sessionID) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.copies[sessionID]
	if kept == nil {
		kept = &keptCopy{peer: peer}
		m.copies[sessionID] = kept
	}
	if time.Now().Before(kept.nextAt) {
		delete(m.busy, sessionID)
		return false
	}
	kept.cancel = cancel
	return true
}

// leaveCopy stops keeping the session's copy, as it is going to a computer
// itself. That one uses the copy it has.
func (m *Mover) leaveCopy(sessionID, to string) {
	m.mu.Lock()
	kept := m.copies[sessionID]
	delete(m.copies, sessionID)
	m.mu.Unlock()
	if kept != nil && kept.peer != to {
		m.work.Go(func() { m.drop(m.life, domain.SessionMove{SessionID: sessionID, PeerDaemonID: kept.peer}) })
	}
}

func (m *Mover) endCopy(sessionID, id string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.copies[sessionID]
	kept.cancel = nil
	if err == nil {
		kept.id, kept.nextAt = id, time.Now().Add(copyEvery-lookEvery/2)
		return
	}
	kept.nextAt = time.Now().Add(tryAgainAfter)
	m.Logger.Info().Err(err).Str("session", sessionID).Msg("no copy of a session could be kept on the other computer")
}

// copyTo brings the session's copy up to date without stopping anything, and
// returns that copy's id. Only the sending ends with sending: git is let finish.
func (m *Mover) copyTo(ctx, sending context.Context, sess *models.Session, peer string) (string, error) {
	if sess.IsQuickChat {
		return "", errQuickChatStays
	}
	packer, err := m.newPacker(ctx, sess)
	if err != nil {
		return "", err
	}
	defer packer.close()
	packed, err := packer.pack(ctx)
	if err != nil {
		return "", err
	}
	if packed.pieces.size() > maxCopyBytes {
		return "", refusef("It is too large to be sent again and again.")
	}
	id := packed.manifest.GetCopyId()
	m.mu.Lock()
	isSame := m.copies[sess.ID].id == id
	m.mu.Unlock()
	if isSame {
		return id, nil
	}
	err = m.offer(sending, domain.SessionMove{SessionID: sess.ID, PeerDaemonID: peer, PeerName: "The other computer"}, packed)
	if sending.Err() != nil && ctx.Err() == nil {
		return "", nil // The session is leaving, or will be looked at again.
	}
	return id, err
}

func (m *Mover) isAsleep() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.wake != nil
}

// Sleep sends the working sessions to the computer chosen for that, and
// returns how many go on there once all are, or time is up.
func (m *Mover) Sleep(ctx context.Context) int {
	m.mu.Lock()
	if m.wake != nil {
		m.wake() // Nobody said that it woke meanwhile.
	}
	asleep, wake := context.WithCancel(m.life)
	m.wake = wake
	m.mu.Unlock()
	standby := m.Standby()
	if standby.DaemonID == "" || standby.DaemonID == m.Peer.DaemonID {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, sleepLimit)
	defer cancel()
	sessions := m.working(ctx)
	var starting, sending sync.WaitGroup
	for _, sess := range sessions {
		starting.Go(func() {
			sending.Add(1)
			if err := m.startSending(ctx, sess, standby.DaemonID, asleep, sending.Done); err != nil {
				sending.Done()
				m.Logger.Info().Err(err).Str("session", sess.ID).Msg("a session stays on a computer that goes to sleep")
			}
		})
	}
	finished := make(chan struct{})
	m.work.Go(func() {
		starting.Wait()
		sending.Wait()
		close(finished)
	})
	select {
	case <-finished:
	case <-ctx.Done():
	}
	moved := 0
	for _, sess := range sessions {
		if move := m.Move(context.WithoutCancel(ctx), sess.ID); move != nil && move.State == domain.SessionGone {
			moved++
		}
	}
	return moved
}

// Wake lets the sessions that did not get away in time go on here, and asks for
// the others if the person wants them back.
func (m *Mover) Wake(ctx context.Context) {
	m.mu.Lock()
	wake := m.wake
	m.wake = nil
	m.mu.Unlock()
	if wake != nil {
		wake()
	}
	m.askBack(ctx)
}

// askBack asks for the sessions that left because this computer slept. Asked
// for or not, that is then settled.
func (m *Mover) askBack(ctx context.Context) {
	moves, err := m.Moves.List(ctx)
	if err != nil {
		m.Logger.Warn().Err(err).Msg("read the sessions that left failed")
		return
	}
	away := map[string][]domain.SessionMove{}
	for _, move := range moves {
		if move.State == domain.SessionGone && move.IsBySleep {
			away[move.PeerDaemonID] = append(away[move.PeerDaemonID], move)
		}
	}
	for peer, left := range away {
		if m.Standby().ShouldComeBack {
			ids := make([]string, len(left))
			for i, move := range left {
				ids[i] = move.SessionID
			}
			if _, err := m.Peer.Ask(ctx, peer, &pb.PeerRequest{Kind: &pb.PeerRequest_ComeBack{ComeBack: &pb.ComeBack{SessionIds: ids}}}); err != nil {
				m.Logger.Info().Err(err).Msg("the other computer could not be asked for its sessions yet")
				continue
			}
		}
		for _, move := range left {
			move.IsBySleep = false
			m.save(ctx, move)
		}
	}
}

// wantedBack remembers that the computer they came from is awake again.
func (m *Mover) wantedBack(ctx context.Context, from string, sessionIDs []string) {
	for _, id := range sessionIDs {
		if move := m.Move(ctx, id); move != nil && move.PeerDaemonID == from && move.State == domain.SessionArrived {
			move.ShouldReturn = true
			m.save(ctx, *move)
		}
	}
}

// sendHome sends back the sessions that are wanted back and at rest.
func (m *Mover) sendHome(ctx context.Context, moves []domain.SessionMove) {
	for _, move := range moves {
		canGo := move.State == domain.SessionArrived || move.State == domain.SessionMoveFailed
		if !move.ShouldReturn || !canGo || time.Now().Before(m.homeAt[move.SessionID]) ||
			len(move.WorkingChats) > 0 || len(m.Host.WorkingChats(ctx, move.SessionID)) > 0 {
			continue
		}
		sess, err := m.Sessions.Get(ctx, move.SessionID)
		if err != nil || sess.ArchivedAt != nil {
			continue
		}
		m.homeAt[sess.ID] = time.Now().Add(tryAgainAfter)
		if err := m.Start(ctx, sess, move.PeerDaemonID); err != nil {
			m.Logger.Info().Err(err).Str("session", sess.ID).Msg("a session can't go home yet")
		}
	}
}
