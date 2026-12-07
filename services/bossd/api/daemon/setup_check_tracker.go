package server

import (
	"context"
	"path/filepath"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

func (s *Server) setupCheckTrackerFacts(ctx context.Context, repo *domain.Repo, fields map[string]domain.RepoSetupField, facts *setupcheck.Facts) {
	facts.Tracker = setupcheck.TrackerFacts{
		MCPServer:  fields[domain.RepoSetupKeyTrackerMCPServer].Value,
		BaseBranch: repo.DefaultBaseBranch,
		Harnesses:  make(map[string]setupcheck.HarnessFact),
	}
	s.setupCheckTrackerStateFacts(ctx, repo, fields, facts)
	if facts.Repo.Tracker == "github" || facts.Tracker.MCPServer == "" || repo.DefaultBaseBranch == "" {
		return
	}
	for _, h := range setupcheck.Harnesses {
		var fact setupcheck.HarnessFact
		if s.setupProbes.ReadAtRef == nil {
			fact.ReadError = "base-branch file reader unavailable"
		} else {
			data, found, err := s.setupProbes.ReadAtRef(ctx, repo.LocalPath, "origin/"+repo.DefaultBaseBranch, h.File)
			if err != nil {
				fact.ReadError = err.Error()
			} else if found {
				fact.BaseFound = true
				fact.BaseData = data
			}
		}
		declared, _ := setupcheck.MCPDeclared(h.File, fact.BaseData, facts.Tracker.MCPServer)
		if !declared && fact.ReadError == "" && s.setupProbes.ReadFile != nil {
			if data, err := s.setupProbes.ReadFile(filepath.Join(repo.LocalPath, h.File)); err == nil {
				fact.WorkingDeclared, _ = setupcheck.MCPDeclared(h.File, data, facts.Tracker.MCPServer)
			}
		}
		facts.Tracker.Harnesses[h.Suffix] = fact
	}
}
