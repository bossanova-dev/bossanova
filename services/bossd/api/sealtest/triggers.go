package sealtest

import (
	"context"
	"fmt"
	"sync"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

func buildTriggerCommandAdapter(cfg DaemonConfig, logger zerolog.Logger) *upstream.CommandHandlerAdapter {
	adapter := &upstream.CommandHandlerAdapter{}
	var triggerKeys upstream.TriggerContentKeys
	if cfg.KeyManager != nil {
		triggerKeys = cfg.KeyManager.manager
	}
	repoResolver := &triggerSingleRepoResolver{
		repo: &models.Repo{
			ID:        cfg.RepoID,
			OriginURL: cfg.RepoOriginURL,
			LocalPath: cfg.RepoLocalPath,
		},
	}
	if cfg.RepoLocalPath != "" {
		adapter.TriggerGates = &upstream.TriggerGateRunner{
			Repos:       repoResolver,
			ContentKeys: triggerKeys,
			GateEnv:     func(upstream.ProofResolver, *models.Repo) (string, []string) { return "", nil },
			Logger:      logger,
		}
	}
	if cfg.OnTriggerCreateSession != nil {
		adapter.Triggers = &upstream.TriggerSessionLauncher{
			Launches:     newTriggerLaunchMemoryStore(),
			Repos:        repoResolver,
			ContentKeys:  triggerKeys,
			Creator:      triggerCreateSessionAdapter{fn: cfg.OnTriggerCreateSession},
			Logger:       logger,
			PollInterval: 10 * time.Millisecond,
		}
	}
	return adapter
}

type triggerSingleRepoResolver struct {
	repo *models.Repo
}

func (r *triggerSingleRepoResolver) GetByOriginURL(_ context.Context, originURL string) (*models.Repo, error) {
	if r.repo == nil || r.repo.OriginURL == "" {
		return nil, domain.ErrNotFound
	}
	if originURL == r.repo.OriginURL || vcs.CanonicalRepoURL(originURL) == vcs.CanonicalRepoURL(r.repo.OriginURL) {
		cloned := *r.repo
		return &cloned, nil
	}
	return nil, domain.ErrNotFound
}

type triggerCreateSessionAdapter struct {
	fn func(ctx context.Context, req *pb.CreateSessionRequest) (string, error)
}

func (a triggerCreateSessionAdapter) StreamCreateSession(ctx context.Context, req *pb.CreateSessionRequest, emit func(*pb.CreateSessionResponse) error) error {
	sessionID, err := a.fn(ctx, req)
	if err != nil {
		return err
	}
	return emit(&pb.CreateSessionResponse{
		Event: &pb.CreateSessionResponse_SessionCreated{
			SessionCreated: &pb.SessionCreated{
				Session: &pb.Session{
					Id:           sessionID,
					RepoId:       req.GetRepoId(),
					Title:        req.GetTitle(),
					Plan:         req.GetPlan(),
					WorktreePath: "/sealtest/" + sessionID,
				},
			},
		},
	})
}

type triggerLaunchMemoryRow struct {
	row   domain.TriggerLaunch
	token string
}

type triggerLaunchMemoryStore struct {
	mu      sync.Mutex
	nextSeq int64
	rows    map[string]*triggerLaunchMemoryRow
}

func newTriggerLaunchMemoryStore() *triggerLaunchMemoryStore {
	return &triggerLaunchMemoryStore{rows: make(map[string]*triggerLaunchMemoryRow)}
}

func (s *triggerLaunchMemoryStore) DeleteOlderThan(_ context.Context, cutoff time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var deleted int64
	for id, entry := range s.rows {
		if entry.row.CreatedAt.Before(cutoff) {
			delete(s.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

func (s *triggerLaunchMemoryStore) Get(_ context.Context, invocationID string) (*domain.TriggerLaunch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.rows[invocationID]
	if !ok {
		return nil, nil
	}
	cp := entry.row
	return &cp, nil
}

func (s *triggerLaunchMemoryStore) Upsert(_ context.Context, invocationID, triggerID string, staleBefore time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.rows[invocationID]; ok {
		if existing.row.SessionID != "" || existing.row.AcceptedSessionID != "" || !existing.row.CreatedAt.Before(staleBefore) {
			return "", false, nil
		}
	}
	s.nextSeq++
	token := fmt.Sprintf("claim-%d", s.nextSeq)
	s.rows[invocationID] = &triggerLaunchMemoryRow{
		row: domain.TriggerLaunch{
			InvocationID: invocationID,
			TriggerID:    triggerID,
			CreatedAt:    time.Now().UTC(),
		},
		token: token,
	}
	return token, true, nil
}

func (s *triggerLaunchMemoryStore) SetSession(_ context.Context, invocationID, token, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.rows[invocationID]
	if !ok || entry.token != token {
		return domain.ErrTriggerLaunchClaimLost
	}
	entry.row.SessionID = sessionID
	return nil
}

func (s *triggerLaunchMemoryStore) Delete(_ context.Context, invocationID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.rows[invocationID]
	if !ok || entry.token != token {
		return nil
	}
	if entry.row.SessionID != "" {
		return nil
	}
	delete(s.rows, invocationID)
	return nil
}

func (s *triggerLaunchMemoryStore) MarkAccepted(_ context.Context, invocationID, token, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.rows[invocationID]
	if !ok || entry.token != token {
		return domain.ErrTriggerLaunchClaimLost
	}
	entry.row.AcceptedSessionID = sessionID
	return nil
}

func (s *triggerLaunchMemoryStore) MarkFinished(_ context.Context, invocationID string, staleBefore time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.rows[invocationID]
	if !ok || entry.row.AcceptedSessionID == "" || entry.row.SessionID != "" || !entry.row.CreatedAt.Before(staleBefore) {
		return false, nil
	}
	entry.row.SessionID = entry.row.AcceptedSessionID
	return true, nil
}
