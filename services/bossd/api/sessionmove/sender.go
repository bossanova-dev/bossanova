package sessionmove

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// pollFirst is how soon the other computer is asked how far it is, and
	// pollEvery how often in the end.
	pollFirst = 200 * time.Millisecond
	pollEvery = 2 * time.Second
	// maxPacks bounds packing again because files changed meanwhile.
	maxPacks = 3
	// maxAsks bounds asking a computer that does not answer, before the session
	// has been handed over.
	maxAsks = 6
)

// errQuickChatStays is for the moves nobody asked for: the files a quick chat
// changed would stay behind.
var errQuickChatStays = refusef("It works in the project's own folder.")

// Check says why each of the sessions could not go on on another computer, ""
// for one that could, and what that computer is called.
func (m *Mover) Check(ctx context.Context, to string, sessions []*models.Session) (computer string, refusals []string, err error) {
	check := &pb.MoveCheck{}
	refusals = make([]string, len(sessions))
	at := map[string]int{}
	for i, sess := range sessions {
		candidate, refusal := m.candidate(ctx, sess)
		if refusals[i] = refusal; refusal == "" {
			at[sess.ID] = i
			check.Candidates = append(check.Candidates, candidate)
		}
	}
	// Asked even when none is left, for its name.
	answer, err := m.Peer.Ask(ctx, to, &pb.PeerRequest{Kind: &pb.PeerRequest_Check{Check: check}})
	if err != nil {
		return "", nil, err
	}
	if answer.GetRefusal() != "" {
		return "", nil, &Refusal{Reason: answer.GetRefusal()}
	}
	for _, candidate := range answer.GetCandidates() {
		if i, ok := at[candidate.GetSessionId()]; ok {
			refusals[i] = candidate.GetRefusal()
			if sessions[i].IsQuickChat && !candidate.GetIsQuickChatKnown() {
				refusals[i] = answer.GetComputerName() + " needs the newest version of Bossanova to take a quick chat."
			}
			delete(at, candidate.GetSessionId())
		}
	}
	for _, i := range at {
		refusals[i] = "It isn't known whether it could go on there."
	}
	return answer.GetComputerName(), refusals, nil
}

// candidate is what the other computer has to know about the session, or why it
// has to stay whatever that computer says.
func (m *Mover) candidate(ctx context.Context, sess *models.Session) (*pb.MoveCandidate, string) {
	repo, err := m.Repos.Get(ctx, sess.RepoID)
	if err != nil {
		return nil, "It could not be read."
	}
	switch {
	case sess.ArchivedAt != nil:
		return nil, "It is archived."
	case sess.IsQuickChat && sess.WorktreePath == repo.LocalPath:
		// Its files are the repository's, which the other computer has too.
	case sess.IsQuickChat || sess.WorktreePath == "" || sess.WorktreePath == repo.LocalPath || sess.BranchName == "":
		return nil, "It has no branch of its own."
	}
	if refusal := m.Host.Refusal(ctx, sess); refusal != "" {
		return nil, refusal
	}
	talks, err := m.conversations(ctx, sess)
	if err != nil {
		m.Logger.Warn().Err(err).Str("session", sess.ID).Msg("read a session's conversations failed")
		return nil, reasonFor(err, "Its conversations could not be read.")
	}
	out := &pb.MoveCandidate{SessionId: sess.ID, RepoOriginUrl: repo.OriginURL, BranchName: sess.BranchName}
	if sess.IsQuickChat {
		out.BranchName, out.IsQuickChat = "", true
	}
	for _, talk := range talks {
		if !slices.Contains(out.AgentNames, talk.agent) {
			out.AgentNames = append(out.AgentNames, talk.agent)
		}
	}
	if m.HasXcode() && !sess.IsQuickChat {
		changed, uncommitted, err := m.Worktrees.ChangedFiles(ctx, sess.WorktreePath, sess.BranchName, sess.BaseBranch)
		if err != nil {
			m.Logger.Warn().Err(err).Str("session", sess.ID).Msg("read a session's changed files failed")
		}
		out.IsXcodeNeeded = slices.ContainsFunc(slices.Concat(changed, uncommitted), isForXcode)
	}
	return out, ""
}

// isForXcode reports whether only Xcode builds the file.
func isForXcode(name string) bool {
	return slices.Contains([]string{".swift", ".xib", ".storyboard", ".entitlements", ".pbxproj", ".xcconfig"}, path.Ext(name))
}

// conversation is one agent's record of a chat.
type conversation struct {
	agent, id string
	files     []*pb.ConversationFile
}

// conversations finds every agent's record of the session's chats.
func (m *Mover) conversations(ctx context.Context, sess *models.Session) ([]conversation, error) {
	chats, err := m.Chats.ListBySession(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	var out []conversation
	add := func(agent string, provider *string, fallback string) error {
		id := fallback
		if provider != nil && *provider != "" {
			id = *provider
		}
		if agent == "" {
			agent = sess.AgentName
		}
		files, err := m.Agents.Export(ctx, agent, &pb.ExportConversationRequest{WorkDir: sess.WorktreePath, AgentSessionId: id})
		if errors.Is(err, ErrUnsupported) {
			return refusef("The conversations of one of its agents can't be moved to another computer yet.")
		}
		if err != nil {
			return fmt.Errorf("read a conversation of %s: %w", agent, err)
		}
		out = append(out, conversation{agent: agent, id: id, files: files})
		return nil
	}
	for _, chat := range chats {
		past, err := m.Handovers.List(ctx, chat.ID)
		if err != nil {
			return nil, err
		}
		for _, before := range past {
			if err := add(before.FromAgentName, before.FromProviderSessionID, chat.AgentSessionID); err != nil {
				return nil, err
			}
		}
		if err := add(chat.AgentName, chat.ProviderSessionID, chat.AgentSessionID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Start sends the session to another computer. It returns once that computer
// has said it could take it; the rest goes on by itself, and Move follows it.
func (m *Mover) Start(ctx context.Context, sess *models.Session, to string) error {
	if to == m.Peer.DaemonID {
		return refusef("It is on this computer.")
	}
	return m.startSending(ctx, sess, to, m.life, func() {})
}

// startSending has the session leave until awake ends, and calls done when it
// has left or stays.
func (m *Mover) startSending(ctx context.Context, sess *models.Session, to string, awake context.Context, done func()) error {
	if !m.claimFromCopy(ctx, sess.ID) {
		return refusef("It is being moved already.")
	}
	move, err := m.begin(ctx, sess, to, awake != m.life)
	if err != nil {
		m.release(sess.ID)
		return err
	}
	m.leaveCopy(sess.ID, to)
	m.run(sess.ID, func(ctx context.Context) {
		defer done()
		m.send(ctx, move, awake)
	})
	return nil
}

func (m *Mover) begin(ctx context.Context, sess *models.Session, to string, isBySleep bool) (domain.SessionMove, error) {
	last := m.Move(ctx, sess.ID)
	if last.IsLeaving() {
		return domain.SessionMove{}, refusef("It is being moved already.")
	}
	if isBySleep && sess.IsQuickChat {
		return domain.SessionMove{}, errQuickChatStays
	}
	name, refusals, err := m.Check(ctx, to, []*models.Session{sess})
	if err != nil {
		return domain.SessionMove{}, err
	}
	if refusals[0] != "" {
		return domain.SessionMove{}, &Refusal{Reason: refusals[0]}
	}
	move := domain.SessionMove{
		SessionID: sess.ID, State: domain.SessionMoving, PeerDaemonID: to, PeerName: name,
		WorkingChats: m.Host.WorkingChats(ctx, sess.ID), IsBySleep: isBySleep,
		// Kept, so that it is tried again when it can't go home yet.
		ShouldReturn: last != nil && last.ShouldReturn && last.PeerDaemonID == to,
	}
	if err := m.Moves.Upsert(ctx, move); err != nil {
		return domain.SessionMove{}, err
	}
	m.Host.Changed(ctx, sess.ID)
	return move, nil
}

func (m *Mover) send(ctx context.Context, move domain.SessionMove, awake context.Context) {
	limited, cancel := context.WithTimeout(ctx, sendLimit)
	defer cancel()
	stop := context.AfterFunc(awake, cancel)
	defer stop()
	if err := m.deliver(limited, move); err != nil {
		if move.IsBySleep && awake.Err() != nil {
			err = refusef("%s woke up before it was on its way.", m.name())
		}
		m.turnBack(ctx, move, err)
		return
	}
	move.State = domain.SessionHandingOver
	if err := m.Moves.Upsert(ctx, move); err != nil {
		m.turnBack(ctx, move, err)
		return
	}
	m.handOver(ctx, move)
}

// deliver stops the session and has the other computer get a copy ready.
func (m *Mover) deliver(ctx context.Context, move domain.SessionMove) error {
	sess, err := m.Sessions.Get(ctx, move.SessionID)
	if err != nil {
		return err
	}
	if err := m.Host.Stop(ctx, sess); err != nil {
		return fmt.Errorf("stop the session: %w", err)
	}
	packer, err := m.newPacker(ctx, sess)
	if err != nil {
		return err
	}
	defer packer.close()
	for range maxPacks {
		packed, err := packer.pack(ctx)
		if err != nil {
			return err
		}
		if err := m.offer(ctx, move, packed); err != nil {
			return err
		}
		// An agent may have been starting when the others were stopped, and a stack
		// being kept in order, or a person, may have changed the files.
		if err := m.Host.Stop(ctx, sess); err != nil {
			return fmt.Errorf("stop the session: %w", err)
		}
		again, err := packer.work(ctx)
		if err != nil {
			return err
		}
		if again == packed.work {
			return nil
		}
	}
	return refusef("Its files kept changing.")
}

// packer packs one session, as often as it has to.
type packer struct {
	m           *Mover
	sess        *models.Session
	query       domain.UnsavedWorkQuery
	dir, bundle string
}

// packed is the session as it was at one moment.
type packed struct {
	work     domain.PackedWork
	manifest *pb.MovedSession
	pieces   source
}

func (m *Mover) newPacker(ctx context.Context, sess *models.Session) (*packer, error) {
	repo, err := m.Repos.Get(ctx, sess.RepoID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(m.Dir, outPrefix)
	if err != nil {
		return nil, err
	}
	return &packer{
		m: m, sess: sess, query: domain.NewUnsavedWorkQuery(repo, sess.WorktreePath, sess.BranchName),
		dir: dir, bundle: filepath.Join(dir, "work.bundle"),
	}, nil
}

func (p *packer) close() { _ = os.RemoveAll(p.dir) }

func (p *packer) work(ctx context.Context) (domain.PackedWork, error) {
	if p.sess.IsQuickChat {
		return domain.PackedWork{}, nil
	}
	return p.m.Worktrees.PackWork(ctx, p.query, p.sess.ID, p.bundle)
}

func (p *packer) pack(ctx context.Context) (packed, error) {
	work, err := p.work(ctx)
	if err != nil {
		return packed{}, err
	}
	out := packed{work: work, pieces: source{}}
	if out.manifest, err = p.m.manifest(ctx, p.sess, work, p.bundle, out.pieces); err != nil {
		return packed{}, err
	}
	if out.pieces.size() > maxMoveBytes {
		return packed{}, refusef("It holds more than %d GB that is only on this computer.", maxMoveBytes>>30)
	}
	return out, nil
}

func (m *Mover) manifest(ctx context.Context, sess *models.Session, work domain.PackedWork, bundle string, pieces source) (*pb.MovedSession, error) {
	candidate, refusal := m.candidate(ctx, sess)
	if refusal != "" {
		return nil, &Refusal{Reason: refusal}
	}
	rows, err := m.Rows.Get(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	out := &pb.MovedSession{
		Candidate: candidate, ComputerName: m.name(), WorktreePath: sess.WorktreePath,
		HeadSha: work.Head, UncommittedSha: work.Uncommitted, StackStartSha: work.StackStart, RowsJson: rows,
	}
	if work.HasBundle {
		if out.Bundle, err = pieces.add(bundle, "work.bundle"); err != nil {
			return nil, err
		}
	}
	talks, err := m.conversations(ctx, sess)
	if err != nil {
		return nil, err
	}
	for _, talk := range talks {
		moved := &pb.MovedConversation{AgentName: talk.agent, AgentSessionId: talk.id}
		for _, file := range talk.files {
			cut, err := pieces.add(file.GetPath(), file.GetName())
			if err != nil {
				return nil, fmt.Errorf("read a conversation of %s: %w", talk.agent, err)
			}
			moved.Files = append(moved.Files, cut)
		}
		out.Conversations = append(out.Conversations, moved)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(out)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	out.CopyId = hex.EncodeToString(sum[:])
	return out, nil
}

// offer sends the session, and the pieces the other computer misses, until this
// very state of it is ready to go on there.
func (m *Mover) offer(ctx context.Context, move domain.SessionMove, session packed) error {
	prepare := &pb.PeerRequest{Kind: &pb.PeerRequest_Prepare{Prepare: session.manifest}}
	status := &pb.PeerRequest{Kind: &pb.PeerRequest_StatusSessionId{StatusSessionId: move.SessionID}}
	request := prepare
	for wait := pollFirst; ; {
		answer, err := m.ask(ctx, move, request)
		if err != nil {
			return err
		}
		switch answer.GetStage() {
		case pb.MoveStage_MOVE_STAGE_READY:
			if answer.GetCopyId() == session.manifest.GetCopyId() {
				return nil
			}
			// An older copy.
			request = prepare
		case pb.MoveStage_MOVE_STAGE_RECEIVING:
			if err := m.sendPieces(ctx, move, session.pieces, answer.GetMissingDigests()); err != nil {
				return err
			}
			request = prepare
			continue
		case pb.MoveStage_MOVE_STAGE_PREPARING:
			request = status
		case pb.MoveStage_MOVE_STAGE_NONE:
			// It restarted, and starts over.
			request = prepare
		default:
			return fmt.Errorf("the other computer answered %s", answer.GetStage())
		}
		if m.pause(ctx, wait) != nil {
			return refusef("%s took too long to get ready.", move.PeerName)
		}
		wait = min(wait*2, pollEvery)
	}
}

func (m *Mover) sendPieces(ctx context.Context, move domain.SessionMove, pieces source, digests []string) error {
	for _, digest := range digests {
		data, err := pieces.read(digest)
		if err != nil {
			return err
		}
		if _, err := m.ask(ctx, move, &pb.PeerRequest{Kind: &pb.PeerRequest_Piece{Piece: &pb.MovePiece{SessionId: move.SessionID, Digest: digest, Data: data}}}); err != nil {
			return err
		}
	}
	return nil
}

// ask repeats a request until it is answered, a few times at most. A refusal is
// an error.
func (m *Mover) ask(ctx context.Context, move domain.SessionMove, req *pb.PeerRequest) (*pb.PeerAnswer, error) {
	for try, wait := 1, time.Second; ; try, wait = try+1, wait*2 {
		answer, err := m.Peer.Ask(ctx, move.PeerDaemonID, req)
		switch {
		case err == nil && answer.GetRefusal() != "":
			return nil, &Refusal{Reason: answer.GetRefusal()}
		case err == nil:
			return answer, nil
		case errors.Is(err, ErrNoKey) || errors.Is(err, errUnreadable):
			return nil, err
		}
		if try == maxAsks || m.pause(ctx, wait) != nil {
			return nil, fmt.Errorf("%w: %w", refusef("%s can't be reached.", move.PeerName), err)
		}
	}
}

// handOver tells the other computer to go on. From the first time that is said
// nothing runs the session here until that computer says it does not have it.
func (m *Mover) handOver(ctx context.Context, move domain.SessionMove) {
	log := m.Logger.With().Str("session", move.SessionID).Logger()
	since := move.UpdatedAt
	if since.IsZero() {
		since = time.Now()
	}
	request := &pb.PeerRequest{Kind: &pb.PeerRequest_Go{Go: &pb.MoveGo{SessionId: move.SessionID, WorkingChatIds: move.WorkingChats, IsBySleep: move.IsBySleep}}}
	for wait := time.Second; ; wait = min(wait*2, time.Minute) {
		answer, err := m.Peer.Ask(ctx, move.PeerDaemonID, request)
		switch {
		case err != nil:
			log.Info().Err(err).Msg("the other computer did not confirm that it goes on; asking again")
		case answer.GetStage() == pb.MoveStage_MOVE_STAGE_LIVE:
			move.State = domain.SessionGone
			m.save(ctx, move)
			m.remove(ctx, move)
			return
		case answer.GetStage() == pb.MoveStage_MOVE_STAGE_NONE, answer.GetStage() == pb.MoveStage_MOVE_STAGE_FAILED:
			m.turnBack(ctx, move, refusef("%s could not go on with it.", move.PeerName))
			return
		}
		if time.Since(since) > handOverLimit {
			m.turnBack(ctx, move, refusef("%s has not answered for a day, so the session goes on here. If it is open there too, archive one of the two.", move.PeerName))
			return
		}
		if m.pause(ctx, wait) != nil {
			return
		}
	}
}

// remove deletes the session that went. What it held stays under a ref.
func (m *Mover) remove(ctx context.Context, move domain.SessionMove) {
	sess, err := m.Sessions.Get(ctx, move.SessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return
	}
	if err == nil {
		err = m.Host.Remove(ctx, sess)
	}
	if err != nil {
		m.Logger.Warn().Err(err).Str("session", move.SessionID).Msg("remove a session that went to another computer failed; the next start tries again")
	}
}

// turnBack lets the session go on here.
func (m *Mover) turnBack(ctx context.Context, move domain.SessionMove, cause error) {
	if ctx.Err() != nil {
		// The daemon is stopping, and Resume does this at its next start.
		return
	}
	m.Logger.Warn().Err(cause).Str("session", move.SessionID).Msg("a session could not be moved")
	working := move.WorkingChats
	move.State, move.WorkingChats = domain.SessionMoveFailed, nil
	move.Error = reasonFor(cause, "Something went wrong on the way.")
	m.save(ctx, move)
	m.Host.Changed(ctx, move.SessionID)
	for _, chat := range working {
		m.Host.Tell(ctx, chat, stayedMessage(m.name(), move.PeerName))
	}
	m.drop(ctx, move)
}

// drop has the other computer forget the copy it prepared. One it cannot be
// told about goes by itself in the end.
func (m *Mover) drop(ctx context.Context, move domain.SessionMove) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanUpLimit)
	defer cancel()
	if _, err := m.ask(ctx, move, &pb.PeerRequest{Kind: &pb.PeerRequest_DropSessionId{DropSessionId: move.SessionID}}); err != nil {
		m.Logger.Info().Err(err).Str("session", move.SessionID).Msg("the other computer was not told to forget a session")
	}
}

// How the two messages open is known to bossalib's userturn, which has a
// conversation show them as events.
const (
	movedPrefix  = "This session has moved from "
	stayedPrefix = "Bossanova stopped you to move this session from "
	checkFirst   = "You may have been stopped in the middle of a step, so check whether the last one finished before you go on. If running it twice could do harm, such as sending, deploying or deleting something, ask first."
)

func movedMessage(from, to string, session *pb.MovedSession, newPath string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s to %s, and you go on here.", movedPrefix, from, to)
	if oldPath := session.GetWorktreePath(); oldPath != newPath {
		fmt.Fprintf(&b, " Its folder was %s and is %s now, so use the new one in every path.", oldPath, newPath)
	}
	if session.GetCandidate().GetIsQuickChat() {
		b.WriteString(" The files there are the ones " + to + " had: what you changed and did not push stayed behind, and so did programs you had started. ")
	} else {
		b.WriteString(" The uncommitted files came along, but programs you had started did not. ")
	}
	b.WriteString(checkFirst)
	return b.String()
}

func stayedMessage(here, there string) string {
	return stayedPrefix + here + " to " + there + ". That did not work, so go on here, in the same folder. Programs you had started are no longer running. " + checkFirst
}
