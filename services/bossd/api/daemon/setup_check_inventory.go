package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

type setupCheckTrackerReader interface {
	ListTeams(context.Context, string) ([]setupcheck.TrackerTeam, error)
	ListStates(context.Context, string, string) ([]string, error)
	FindLabels(context.Context, string, string, []string) ([]string, error)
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
	teams, err := reader.ListTeams(ctx, repo.LinearAPIKey)
	if err != nil {
		inv.StateListing = inventoryListing("list Linear teams", nil, err)
		inv.LabelListing = inv.StateListing
		return
	}
	teamID, ok := inventoryTeamID(teams, facts.Repo.TrackerTeam, fields[domain.RepoSetupKeyTrackerTeamKey].Value)
	if !ok {
		var names []string
		for _, team := range teams {
			names = append(names, team.Name)
		}
		slices.Sort(names)
		inv.TeamError = fmt.Sprintf("configured team %q is unavailable or ambiguous; visible teams: %s", facts.Repo.TrackerTeam, strings.Join(names, ", "))
		return
	}
	states, err := reader.ListStates(ctx, repo.LinearAPIKey, teamID)
	inv.StateListing = inventoryListing("list Linear workflow states", states, err)
	var wanted []string
	for _, label := range inv.Labels {
		wanted = append(wanted, label.Name)
	}
	labels, err := reader.FindLabels(ctx, repo.LinearAPIKey, teamID, wanted)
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
