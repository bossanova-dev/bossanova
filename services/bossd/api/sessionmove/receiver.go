package sessionmove

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// handle answers what another computer of the same person asks.
func (m *Mover) handle(ctx context.Context, from string, req *pb.PeerRequest) *pb.PeerAnswer {
	var answer *pb.PeerAnswer
	var err error
	switch kind := req.GetKind().(type) {
	case *pb.PeerRequest_Check:
		answer = &pb.PeerAnswer{}
		for _, candidate := range kind.Check.GetCandidates() {
			_, refusal := m.accept(ctx, candidate)
			answer.Candidates = append(answer.Candidates, &pb.MoveCandidateAnswer{SessionId: candidate.GetSessionId(), Refusal: refusal, IsQuickChatKnown: true})
		}
	case *pb.PeerRequest_Prepare:
		answer, err = m.prepare(ctx, from, kind.Prepare)
	case *pb.PeerRequest_Piece:
		if err = checkSessionID(kind.Piece.GetSessionId()); err == nil {
			answer, err = &pb.PeerAnswer{}, m.pieces(kind.Piece.GetSessionId()).put(kind.Piece)
		}
	case *pb.PeerRequest_StatusSessionId:
		answer = m.stage(ctx, from, kind.StatusSessionId)
	case *pb.PeerRequest_Go:
		answer = m.goOn(ctx, from, kind.Go)
	case *pb.PeerRequest_DropSessionId:
		answer, err = &pb.PeerAnswer{}, m.dropped(ctx, from, kind.DropSessionId)
	case *pb.PeerRequest_ComeBack:
		answer = &pb.PeerAnswer{}
		m.wantedBack(ctx, from, kind.ComeBack.GetSessionIds())
	default:
		err = refusef("%s needs a newer version of Bossanova.", m.name())
	}
	if err != nil {
		m.Logger.Warn().Err(err).Msg("a session from another computer could not be taken")
		answer = &pb.PeerAnswer{Refusal: reasonFor(err, "Something went wrong on "+m.name()+".")}
	}
	answer.ComputerName = m.name()
	return answer
}

func (m *Mover) pieces(sessionID string) pieceDir {
	return pieceDir(filepath.Join(m.scratch(sessionID), "pieces"))
}

func checkSessionID(id string) error {
	if !sessionIDPattern.MatchString(id) {
		return errors.New("the session is malformed")
	}
	return nil
}

// accept finds the repository the session belongs to here, or says why it could
// not go on on this computer.
func (m *Mover) accept(ctx context.Context, c *pb.MoveCandidate) (repo *models.Repo, refusal string) {
	repos, err := m.Repos.List(ctx)
	if err != nil {
		m.Logger.Warn().Err(err).Msg("list repositories for a moving session failed")
		return nil, m.name() + " could not read its repositories."
	}
	origin := vcs.NormalizeRepoURL(c.GetRepoOriginUrl())
	for _, known := range repos {
		if origin != "" && vcs.NormalizeRepoURL(known.OriginURL) == origin {
			repo = known
			break
		}
	}
	if repo == nil {
		return nil, m.name() + " doesn't have this repository."
	}
	for _, name := range c.GetAgentNames() {
		if refusal := m.Agents.Refusal(ctx, name); refusal != "" {
			return nil, m.name() + " " + refusal + "."
		}
	}
	if c.GetIsXcodeNeeded() && !m.HasXcode() {
		return nil, m.name() + " has no Xcode."
	}
	if _, err := m.Sessions.Get(ctx, c.GetSessionId()); !errors.Is(err, domain.ErrNotFound) {
		return nil, m.name() + " has this session already."
	}
	others, err := m.Sessions.ListActive(ctx, repo.ID)
	if err != nil {
		m.Logger.Warn().Err(err).Msg("list sessions for a moving session failed")
		return nil, m.name() + " could not read its sessions."
	}
	for _, other := range others {
		if !c.GetIsQuickChat() && other.BranchName == c.GetBranchName() {
			return nil, "Another session on " + m.name() + " works on the same branch."
		}
	}
	return repo, ""
}

// prepare gets the session ready once all its pieces are here.
func (m *Mover) prepare(ctx context.Context, from string, manifest *pb.MovedSession) (*pb.PeerAnswer, error) {
	id := manifest.GetCandidate().GetSessionId()
	if err := checkSessionID(id); err != nil {
		return nil, err
	}
	if now := m.stage(ctx, from, id); now.GetStage() == pb.MoveStage_MOVE_STAGE_PREPARING ||
		now.GetStage() == pb.MoveStage_MOVE_STAGE_READY && now.GetCopyId() == manifest.GetCopyId() {
		return now, nil
	}
	if _, refusal := m.accept(ctx, manifest.GetCandidate()); refusal != "" {
		return nil, &Refusal{Reason: refusal}
	}
	missing, err := m.pieces(id).missing(movedFiles(manifest))
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_RECEIVING, MissingDigests: missing}, nil
	}
	encoded, err := proto.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	move := domain.SessionMove{
		SessionID: id, State: domain.SessionPreparing, PeerDaemonID: from, PeerName: manifest.GetComputerName(), Manifest: encoded,
	}
	if !m.claim(id) {
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_PREPARING}, nil
	}
	var before *pb.MovedSession
	if last := m.Move(ctx, id); last != nil && last.PeerDaemonID == from && last.State == domain.SessionReady {
		before = manifestOf(*last)
		move.WorktreePath, move.Error = last.WorktreePath, last.Error
	}
	if err := m.Moves.Upsert(ctx, move); err != nil {
		m.release(id)
		return nil, err
	}
	m.run(id, func(ctx context.Context) { m.setUp(ctx, move, before, manifest) })
	return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_PREPARING}, nil
}

// setUp makes the session's copy, or brings the one of before up to date.
func (m *Mover) setUp(ctx context.Context, move domain.SessionMove, before, manifest *pb.MovedSession) {
	ctx, cancel := context.WithTimeout(ctx, sendLimit)
	defer cancel()
	err := m.unpack(ctx, &move, before, manifest)
	if err != nil && before != nil && m.life.Err() == nil {
		m.Logger.Warn().Err(err).Str("session", move.SessionID).Msg("a copy of a session could not be brought up to date; making it again")
		if err := m.clearWorktree(ctx, move.WorktreePath, manifest.GetCandidate().GetRepoOriginUrl()); err != nil {
			m.Logger.Warn().Err(err).Str("session", move.SessionID).Msg("remove the old copy of a session failed")
		}
		move.WorktreePath, move.Error = "", ""
		err = m.unpack(ctx, &move, nil, manifest)
	}
	if m.life.Err() != nil {
		return // Resume forgets it.
	}
	ctx = context.WithoutCancel(ctx)
	if err == nil {
		m.pieces(move.SessionID).keepOnly(movedFiles(manifest))
		move.State = domain.SessionReady
		m.save(ctx, move)
		return
	}
	m.Logger.Warn().Err(err).Str("session", move.SessionID).Msg("a session from another computer could not be set up")
	m.forget(ctx, move)
	move.State, move.Manifest, move.WorktreePath = domain.SessionUnprepared, nil, ""
	move.Error = reasonFor(err, m.name()+" could not set it up.")
	m.save(ctx, move)
}

// unpack makes the session's branch, worktree and conversations, out of the
// ones of before when there are any. move.Error is then the setup script's,
// which does not stop a session.
func (m *Mover) unpack(ctx context.Context, move *domain.SessionMove, before, manifest *pb.MovedSession) error {
	repo, refusal := m.accept(ctx, manifest.GetCandidate())
	if refusal != "" {
		return &Refusal{Reason: refusal}
	}
	pieces, dir := m.pieces(move.SessionID), filepath.Join(m.scratch(move.SessionID), "files")
	var bundle string
	if manifest.GetBundle() != nil {
		var err error
		if bundle, err = pieces.join(manifest.GetBundle(), dir); err != nil {
			return err
		}
	}
	var err error
	path := repo.LocalPath
	switch {
	case manifest.GetCandidate().GetIsQuickChat():
		// It works in the repository's own folder, which is never a move's to make
		// or clear away, so move.WorktreePath stays empty.
	case before != nil:
		err = m.Worktrees.RefreshMoved(ctx, repo, move.WorktreePath, manifest.GetCandidate().GetBranchName(), move.SessionID, bundle, workOf(before), workOf(manifest))
		path = move.WorktreePath
	default:
		err = m.open(ctx, move, repo, bundle, manifest)
		path = move.WorktreePath
	}
	if err != nil {
		return err
	}
	for i, talk := range manifest.GetConversations() {
		if err := m.importConversation(ctx, filepath.Join(dir, "conversation-"+strconv.Itoa(i)), path, manifest.GetWorktreePath(), talk, pieces); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mover) open(ctx context.Context, move *domain.SessionMove, repo *models.Repo, bundle string, manifest *pb.MovedSession) error {
	work, branch := workOf(manifest), manifest.GetCandidate().GetBranchName()
	if err := m.Worktrees.UnpackWork(ctx, repo.LocalPath, repo.DefaultBaseBranch, branch, move.SessionID, bundle, work); err != nil {
		return err
	}
	path, err := m.Worktrees.MovedWorktreePath(repo, branch)
	if err != nil {
		return err
	}
	// Saved first, so that a restart knows what to clear away.
	move.WorktreePath = path
	if err := m.Moves.Upsert(ctx, *move); err != nil {
		return err
	}
	setupErr, err := m.Worktrees.OpenMoved(ctx, repo, path, branch, work.Uncommitted)
	if err != nil {
		return err
	}
	if setupErr != nil {
		move.Error = setupErr.Error()
	}
	return nil
}

func workOf(manifest *pb.MovedSession) domain.PackedWork {
	return domain.PackedWork{
		Head: manifest.GetHeadSha(), Uncommitted: manifest.GetUncommittedSha(),
		StackStart: manifest.GetStackStartSha(), HasBundle: manifest.GetBundle() != nil,
	}
}

// manifestOf is what the move's session was sent as, nil when it can't be read.
func manifestOf(move domain.SessionMove) *pb.MovedSession {
	var manifest pb.MovedSession
	if move.Manifest == nil || proto.Unmarshal(move.Manifest, &manifest) != nil {
		return nil
	}
	return &manifest
}

func (m *Mover) importConversation(ctx context.Context, dir, path, previousPath string, talk *pb.MovedConversation, pieces pieceDir) error {
	if len(talk.GetFiles()) == 0 {
		return nil // The agent had not said anything yet.
	}
	for _, file := range talk.GetFiles() {
		if _, err := pieces.join(file, dir); err != nil {
			return err
		}
	}
	isImported, err := m.Agents.Import(ctx, talk.GetAgentName(), &pb.ImportConversationRequest{
		WorkDir: path, AgentSessionId: talk.GetAgentSessionId(), PreviousWorkDir: previousPath, Directory: dir,
	})
	if err != nil {
		return fmt.Errorf("take over a conversation of %s: %w", talk.GetAgentName(), err)
	}
	if !isImported {
		return fmt.Errorf("take over a conversation of %s: the agent found none in it", talk.GetAgentName())
	}
	return nil
}

func (m *Mover) stage(ctx context.Context, from, sessionID string) *pb.PeerAnswer {
	move := m.Move(ctx, sessionID)
	if move == nil || move.PeerDaemonID != from {
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_NONE}
	}
	switch move.State {
	case domain.SessionPreparing:
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_PREPARING}
	case domain.SessionReady:
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_READY, CopyId: manifestOf(*move).GetCopyId()}
	case domain.SessionArrived:
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_LIVE}
	case domain.SessionUnprepared:
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_FAILED, Refusal: move.Error}
	default:
		return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_NONE}
	}
}

// goOn makes the prepared copy the session. LIVE says it is; NONE and FAILED
// that it is not and will not be; after any other the other computer asks
// again.
func (m *Mover) goOn(ctx context.Context, from string, req *pb.MoveGo) *pb.PeerAnswer {
	id := req.GetSessionId()
	if answer := m.stage(ctx, from, id); answer.GetStage() == pb.MoveStage_MOVE_STAGE_LIVE || !m.claim(id) {
		return answer
	}
	answer, move := m.arrive(ctx, from, req)
	if move == nil {
		m.release(id)
		return answer
	}
	m.run(id, func(ctx context.Context) { m.tellArrived(ctx, *move) })
	return answer
}

func (m *Mover) arrive(ctx context.Context, from string, req *pb.MoveGo) (*pb.PeerAnswer, *domain.SessionMove) {
	id := req.GetSessionId()
	answer := m.stage(ctx, from, id)
	if answer.GetStage() != pb.MoveStage_MOVE_STAGE_READY {
		return answer, nil
	}
	move := m.Move(ctx, id)
	log := m.Logger.With().Str("session", id).Logger()
	switch _, err := m.Sessions.Get(ctx, id); {
	case errors.Is(err, domain.ErrNotFound):
		if err := m.adopt(ctx, *move); err != nil {
			log.Error().Err(err).Msg("take over a session from another computer failed")
			return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_FAILED}, nil
		}
	case err != nil:
		return answer, nil
	}
	move.State, move.WorkingChats, move.Error = domain.SessionArrived, req.GetWorkingChatIds(), ""
	move.IsBySleep = req.GetIsBySleep()
	if err := m.Moves.Upsert(ctx, *move); err != nil {
		log.Error().Err(err).Msg("save that a session arrived failed")
		return answer, nil
	}
	m.Host.Arrived(ctx, id)
	log.Info().Str("from", move.PeerName).Msg("a session arrived from another computer")
	return &pb.PeerAnswer{Stage: pb.MoveStage_MOVE_STAGE_LIVE}, move
}

func (m *Mover) adopt(ctx context.Context, move domain.SessionMove) error {
	var manifest pb.MovedSession
	if err := proto.Unmarshal(move.Manifest, &manifest); err != nil {
		return err
	}
	repo, refusal := m.accept(ctx, manifest.GetCandidate())
	if refusal != "" {
		return &Refusal{Reason: refusal}
	}
	place := domain.SessionPlace{RepoID: repo.ID, WorktreePath: move.WorktreePath, SetupError: move.Error}
	if manifest.GetCandidate().GetIsQuickChat() {
		place.WorktreePath, place.IsRepoFolder = repo.LocalPath, true
	}
	return m.Rows.Create(ctx, move.SessionID, manifest.GetRowsJson(), place)
}

// tellArrived has the agents that were at work go on, and clears away what the
// session came in.
func (m *Mover) tellArrived(ctx context.Context, move domain.SessionMove) {
	if move.Manifest == nil {
		return
	}
	var manifest pb.MovedSession
	if err := proto.Unmarshal(move.Manifest, &manifest); err != nil {
		m.Logger.Warn().Err(err).Str("session", move.SessionID).Msg("read where a session came from failed")
	}
	path := move.WorktreePath
	if sess, err := m.Sessions.Get(ctx, move.SessionID); err == nil {
		path = sess.WorktreePath
	}
	for _, chat := range move.WorkingChats {
		m.Host.Tell(ctx, chat, movedMessage(move.PeerName, m.name(), &manifest, path))
	}
	if ctx.Err() != nil {
		return
	}
	move.WorkingChats, move.Manifest = nil, nil
	m.save(ctx, move)
	m.clearScratch(move.SessionID)
}

// dropped forgets a copy the other computer no longer wants to hand over.
func (m *Mover) dropped(ctx context.Context, from, sessionID string) error {
	if err := checkSessionID(sessionID); err != nil {
		return err
	}
	move := m.Move(ctx, sessionID)
	if move == nil || move.PeerDaemonID != from ||
		(move.State != domain.SessionPreparing && move.State != domain.SessionReady && move.State != domain.SessionUnprepared) {
		return nil
	}
	if !m.claim(sessionID) {
		return errors.New("the session is still being set up")
	}
	defer m.release(sessionID)
	m.forget(ctx, *move)
	return nil
}

// forget clears away a copy that never became a session. Its branch stays: the
// next try takes it over.
func (m *Mover) forget(ctx context.Context, move domain.SessionMove) {
	log := m.Logger.With().Str("session", move.SessionID).Logger()
	var manifest pb.MovedSession
	if err := proto.Unmarshal(move.Manifest, &manifest); err != nil {
		log.Warn().Err(err).Msg("read a session that is not coming failed")
	}
	if _, err := os.Lstat(move.WorktreePath); move.WorktreePath != "" && err == nil {
		if err := m.clearWorktree(ctx, move.WorktreePath, manifest.GetCandidate().GetRepoOriginUrl()); err != nil {
			log.Warn().Err(err).Msg("remove the worktree of a session that is not coming failed")
		}
	}
	m.clearScratch(move.SessionID)
	if err := m.Moves.Delete(ctx, move.SessionID); err != nil {
		log.Warn().Err(err).Msg("forget a session that is not coming failed")
	}
}

func (m *Mover) clearWorktree(ctx context.Context, path, originURL string) error {
	repos, err := m.Repos.List(ctx)
	if err != nil {
		return err
	}
	origin := vcs.NormalizeRepoURL(originURL)
	for _, repo := range repos {
		if vcs.NormalizeRepoURL(repo.OriginURL) == origin {
			return m.Worktrees.Archive(ctx, repo.DisplayName, repo.WorktreeBaseDir, path)
		}
	}
	return errors.New("its repository is not here any more")
}
