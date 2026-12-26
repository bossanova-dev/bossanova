package skills

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/recurser/bossalib/kit/trackerkey"
)

// A config that lists several Linear teams (trackerConfig.linear.teams) must not
// also name a single one, so boss init keeps the list as it is and pins, maps and
// creates nothing for one team.

func checkListedTeam(teams []trackerkey.Team, flag string) error {
	flag = strings.TrimSpace(flag)
	if flag == "" || slices.ContainsFunc(teams, func(team trackerkey.Team) bool {
		return strings.EqualFold(team.Key, flag) || strings.EqualFold(team.Name, flag)
	}) {
		return nil
	}
	return fmt.Errorf("--team %q is not one of the Linear teams %s lists (%s); add an entry to trackerConfig.linear.teams there instead; nothing written", flag, ConfigFilename, trackerkey.TeamKeys(teams))
}

func keepListedTeams(out io.Writer, teams []trackerkey.Team, opts initOptions) error {
	if err := checkListedTeam(teams, opts.team); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Tracker teams: %s — kept as %s lists them\n", trackerkey.TeamKeys(teams), ConfigFilename)
	if opts.createLabels {
		_, _ = fmt.Fprintln(out, "--create-labels: several Linear teams are listed, so no labels were looked up or created; boss init check names each team's missing labels")
	}
	return nil
}

func resolveLinearTeam(out io.Writer, bridge *nodeBridge, opts initOptions, ov linearOverrides) (initTracker, linearOverrides, error) {
	tracker, err := resolveInitTracker(context.Background(), bridge, opts)
	if err != nil {
		return tracker, ov, err
	}
	if opts.mapRoles && tracker.teamID != "" {
		team := linearTeam{ID: tracker.teamID, Name: tracker.team, Key: tracker.teamKey}
		ov, err = runLinearMapping(context.Background(), out, opts.linear, team, ov, opts.createLabels, opts.applied)
		if err != nil {
			return tracker, ov, fmt.Errorf("%w; nothing written", err)
		}
	} else if opts.createLabels {
		_, _ = fmt.Fprintln(out, "--create-labels: no Linear team was verified with LINEAR_API_KEY, so no labels were looked up or created")
	}
	return tracker, ov, nil
}

func (iv *initInterview) listedTeams() []trackerkey.Team {
	if iv.opts.tracker == "github" || (iv.force && !iv.opts.mergeExisting) {
		return nil
	}
	existing, err := os.ReadFile(filepath.Join(iv.repoDir, ConfigFilename))
	if err != nil {
		return nil
	}
	return trackerkey.ParseTeams(existing)
}
