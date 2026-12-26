package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/trackerkey"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

type setupCheckTrackerReader interface {
	ListTeams(ctx context.Context, endpoint, key string) ([]setupcheck.TrackerTeam, error)
	ListStates(ctx context.Context, endpoint, key, teamID string) ([]string, error)
	FindLabels(ctx context.Context, endpoint, key, teamID string, names []string) ([]string, error)
	GitHubLabels(context.Context, string) ([]string, error)
}

func (s *Server) setupCheckTrackerStateFacts(ctx context.Context, repo *domain.Repo, fields map[string]domain.RepoSetupField, facts *setupcheck.Facts) {
	inv := &facts.Tracker.Inventory
	inv.HasKey = repo.LinearAPIKey != ""
	if err := json.Unmarshal([]byte(fields[domain.RepoSetupKeyTrackerStates].Value), &inv.States); err != nil {
		inv.TeamError = "resolver omitted tracker state roles"
		return
	}
	if err := json.Unmarshal([]byte(fields[domain.RepoSetupKeyTrackerLabels].Value), &inv.Labels); err != nil {
		inv.TeamError = "resolver omitted required tracker labels"
		return
	}
	reader := s.setupProbes.Tracker
	if teams := fields[domain.RepoSetupKeyTrackerTeams].Value; teams != "" {
		s.setupCheckTeamFacts(ctx, repo, teams, facts)
		return
	}
	if reader == nil || facts.Repo.TrackerReadiness != "ready" {
		return
	}
	if facts.Repo.Tracker == "github" {
		repository := fields[domain.RepoSetupKeyTrackerRepository].Value
		if strings.TrimSpace(repository) == "" {
			inv.TeamError = "no GitHub repository configured"
			return
		}
		names, err := reader.GitHubLabels(ctx, repository)
		inv.StateListing = inventoryListing("gh label list", names, err)
		inv.LabelListing = inv.StateListing
		return
	}
	if facts.Repo.Tracker != "linear" || !inv.HasKey {
		return
	}
	endpoint, err := linearEndpoint(repo)
	if err != nil {
		inv.KeyWithheld = err.Error()
		return
	}
	readLinearInventory(ctx, reader, endpoint, repo.LinearAPIKey, trackerkey.Team{Name: facts.Repo.TrackerTeam, Key: fields[domain.RepoSetupKeyTrackerTeamKey].Value}, inv)
}

func (s *Server) setupCheckTeamFacts(ctx context.Context, repo *domain.Repo, value string, facts *setupcheck.Facts) {
	var entries []struct {
		Team      string                    `json:"team"`
		TeamKey   string                    `json:"teamKey"`
		APIKeyEnv string                    `json:"apiKeyEnv"`
		States    map[string]string         `json:"states"`
		Labels    []setupcheck.TrackerLabel `json:"labels"`
	}
	if err := json.Unmarshal([]byte(value), &entries); err != nil {
		facts.Repo.ResolverError = "resolver returned unreadable tracker teams"
		return
	}
	endpoint, err := linearEndpoint(repo)
	if err != nil && hasTeamKey(repo, func(team trackerkey.Team) string { return storedTeamKey(repo, team) }) {
		facts.Tracker.Inventory.KeyWithheld = err.Error()
		return
	}
	teams := make([]setupcheck.TeamInventory, len(entries))
	var running []<-chan struct{}
	for i, entry := range entries {
		inv := &teams[i]
		inv.Team = trackerkey.Team{Name: entry.Team, Key: entry.TeamKey, KeyEnv: entry.APIKeyEnv}
		key := storedTeamKey(repo, inv.Team)
		inv.States, inv.Labels, inv.HasKey = entry.States, entry.Labels, key != ""
		if s.setupProbes.Tracker == nil || !inv.HasKey {
			continue
		}
		wanted := trackerkey.Team{Name: entry.TeamKey, Key: entry.TeamKey}
		running = append(running, safego.Go(s.logger, func() {
			readLinearInventory(ctx, s.setupProbes.Tracker, endpoint, key, wanted, &inv.TrackerInventory)
		}))
	}
	for _, done := range running {
		<-done
	}
	facts.Tracker.Teams = teams
}

func readLinearInventory(ctx context.Context, reader setupCheckTrackerReader, endpoint, key string, team trackerkey.Team, inv *setupcheck.TrackerInventory) {
	teams, err := reader.ListTeams(ctx, endpoint, key)
	if err != nil {
		inv.StateListing = inventoryListing("list Linear teams", nil, err)
		inv.LabelListing = inv.StateListing
		return
	}
	teamID, ok := inventoryTeamID(teams, team.Name, team.Key)
	if !ok {
		var names []string
		for _, visible := range teams {
			names = append(names, visible.Name)
		}
		slices.Sort(names)
		inv.TeamError = fmt.Sprintf("configured team %q is unavailable or ambiguous; visible teams: %s", team.Name, strings.Join(names, ", "))
		return
	}
	states, err := reader.ListStates(ctx, endpoint, key, teamID)
	inv.StateListing = inventoryListing("list Linear workflow states", states, err)
	var wanted []string
	for _, label := range inv.Labels {
		wanted = append(wanted, label.Name)
	}
	labels, err := reader.FindLabels(ctx, endpoint, key, teamID, wanted)
	inv.LabelListing = inventoryListing("find Linear labels", labels, err)
}

func inventoryListing(op string, names []string, err error) setupcheck.TrackerListing {
	listing := setupcheck.TrackerListing{Op: op, Names: names, Read: true}
	if err != nil {
		listing.Names = nil
		listing.ErrorClass = "request failed"
		var classified interface{ Class() string }
		if errors.As(err, &classified) {
			class := classified.Class()
			switch class {
			case "unauthorized", "forbidden", "request failed", "GraphQL error", "unreadable response", "truncated", "gh failed", "unreadable labels":
				listing.ErrorClass = class
			default:
				var status int
				if _, scanErr := fmt.Sscanf(class, "HTTP status %d", &status); scanErr == nil && class == fmt.Sprintf("HTTP status %d", status) && status >= 100 && status <= 599 {
					listing.ErrorClass = class
				}
			}
		}
	}
	return listing
}

func inventoryTeamID(teams []setupcheck.TrackerTeam, name, key string) (string, bool) {
	match := func(byKey bool) (string, int) {
		var id string
		count := 0
		for _, team := range teams {
			matches := strings.EqualFold(strings.TrimSpace(team.Key), strings.TrimSpace(key)) && strings.TrimSpace(key) != ""
			if !byKey {
				matches = strings.EqualFold(strings.TrimSpace(team.Name), strings.TrimSpace(name)) || strings.EqualFold(strings.TrimSpace(team.Key), strings.TrimSpace(name))
			}
			if matches {
				id = team.ID
				count++
			}
		}
		return id, count
	}
	if id, count := match(true); count > 0 {
		return id, count == 1 && id != ""
	}
	id, count := match(false)
	return id, count == 1 && id != ""
}
