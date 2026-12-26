package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/daemon/trackerref"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/trackerkey"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/session"
)

var errTrackerTeam = errors.New("no usable Linear team")

func linearTeams(repo *models.Repo) []trackerkey.Team {
	if session.ReadTrackerConfig(repo.LocalPath).Adapter != "linear" {
		return nil
	}
	return trackerkey.ReadTeams(repo.LocalPath)
}

func storedTeamKey(repo *models.Repo, team trackerkey.Team) string {
	if team.KeyEnv == trackerkey.DefaultName {
		return repo.LinearAPIKey
	}
	return repo.TrackerKeys[team.KeyEnv]
}

func hasTeamKey(repo *models.Repo, key func(trackerkey.Team) string) bool {
	return slices.ContainsFunc(trackerkey.ReadTeams(repo.LocalPath), func(team trackerkey.Team) bool { return key(team) != "" })
}

func teamKeyGap(repo *models.Repo, team trackerkey.Team) string {
	switch {
	case team.KeyEnv == "":
		return team.String() + " names no valid apiKeyEnv in .boss-skills.json"
	case storedTeamKey(repo, team) == "":
		return fmt.Sprintf("%s has no key: %s is not stored for this repo", team, team.KeyEnv)
	}
	return ""
}

func teamForTicket(teams []trackerkey.Team, id string) (trackerkey.Team, error) {
	team, ok := trackerkey.TeamForTicket(teams, id)
	if !ok {
		prefix, _, _ := strings.Cut(id, "-")
		return team, fmt.Errorf("%w: no configured team has the ticket prefix %s (configured: %s)", errTrackerTeam, prefix, trackerkey.TeamKeys(teams))
	}
	return team, nil
}

func repoForTicket(repo *models.Repo, id string) (*models.Repo, error) {
	teams := linearTeams(repo)
	if len(teams) == 0 {
		return repo, nil
	}
	ticket, ok := trackerref.ParseID(id)
	if !ok {
		return nil, session.ErrTrackerIssueNotFound
	}
	team, err := teamForTicket(teams, ticket)
	if err != nil {
		return nil, err
	}
	if gap := teamKeyGap(repo, team); gap != "" {
		return nil, fmt.Errorf("%w: %s", errTrackerTeam, gap)
	}
	return repoForTeam(repo, team), nil
}

func repoForTeam(repo *models.Repo, team trackerkey.Team) *models.Repo {
	scoped := *repo
	scoped.LinearAPIKey = storedTeamKey(repo, team)
	return &scoped
}

type teamListing struct {
	issues []*pb.TrackerIssue
	err    error
}

func listTeamIssues(ctx context.Context, logger zerolog.Logger, sources func() []plugin.TaskSource, repo *models.Repo, teams []trackerkey.Team, query string) ([]*pb.TrackerIssue, error) {
	if id, ok := trackerref.ParseID(query); ok {
		team, err := teamForTicket(teams, id)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		teams = []trackerkey.Team{team}
	}

	listings := make(map[string]*teamListing, len(teams))
	var source plugin.TaskSource
	var shared map[string]string
	var running []<-chan struct{}
	for _, team := range teams {
		if _, isListed := listings[team.KeyEnv]; isListed || teamKeyGap(repo, team) != "" {
			continue
		}
		if source == nil {
			var err error
			if source, shared, err = trackerSource(ctx, sources, repoForTeam(repo, team), "linear"); err != nil {
				return nil, connect.NewError(connect.CodeFailedPrecondition, err)
			}
		}
		config := maps.Clone(shared)
		config["linear_api_key"] = storedTeamKey(repo, team)
		listing := &teamListing{err: errors.New("the listing did not finish")}
		listings[team.KeyEnv] = listing
		running = append(running, safego.Go(logger, func() {
			listing.issues, listing.err = source.ListAvailableIssues(ctx, repo.OriginURL, query, config)
		}))
	}
	for _, done := range running {
		<-done
	}

	rows := make([][]*pb.TrackerIssue, 0, len(teams))
	var failures []string
	for _, team := range teams {
		failure := teamKeyGap(repo, team)
		if listing := listings[team.KeyEnv]; listing != nil {
			if listing.err == nil {
				rows = append(rows, issuesOfTeam(listing.issues, team))
				continue
			}
			failure = cmp.Or(failure, fmt.Sprintf("%s: %v", team, listing.err))
		}
		logger.Warn().Str("repo_id", repo.ID).Str("team", team.Key).Str("reason", failure).Msg("list tracker issues: team left out")
		failures = append(failures, failure)
	}
	if len(rows) == 0 {
		code := connect.CodeInternal
		if len(listings) == 0 {
			code = connect.CodeFailedPrecondition
		}
		return nil, connect.NewError(code, fmt.Errorf("list tracker issues: %s", strings.Join(failures, "; ")))
	}
	return interleave(rows), nil
}

func issuesOfTeam(issues []*pb.TrackerIssue, team trackerkey.Team) []*pb.TrackerIssue {
	var own []*pb.TrackerIssue
	for _, issue := range issues {
		if _, ok := trackerkey.TeamForTicket([]trackerkey.Team{team}, issue.GetExternalId()); ok {
			own = append(own, issue)
		}
	}
	return own
}

func interleave[T any](lists [][]T) []T {
	var out []T
	for i := 0; slices.ContainsFunc(lists, func(list []T) bool { return i < len(list) }); i++ {
		for _, list := range lists {
			if i < len(list) {
				out = append(out, list[i])
			}
		}
	}
	return out
}
