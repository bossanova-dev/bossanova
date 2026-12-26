package setupcheck

import (
	"fmt"
	"strings"

	"github.com/recurser/bossalib/kit/trackerkey"
)

// TeamInventory is what one team of a several-team checkout needs and what its
// own workspace holds.
type TeamInventory struct {
	TrackerInventory
	Team trackerkey.Team
}

func evaluateTrackerTeams(c Check, f Facts) Result {
	r := baseResult(c)
	r.Status = StatusOK
	var evidence, tasks []string
	for _, team := range f.Tracker.Teams {
		one := f
		one.Repo.TrackerTeam = nonEmpty(team.Team.Name, team.Team.Key)
		one.Tracker.Teams = nil
		one.Tracker.Inventory = team.TrackerInventory
		result := evaluateTrackerInventory(c, one)
		if !team.HasKey {
			result.Evidence = fmt.Sprintf("no key: %s is not stored for this repository", team.Team.KeyEnv)
		}
		label := team.Team.Key + " (" + team.Team.Name + ")"
		evidence = append(evidence, label+": "+result.Evidence)
		if result.Status == StatusOK {
			continue
		}
		if r.Status != StatusMissing {
			r.Status = result.Status
		}
		r.Fix = teamFix(c, f, team, result)
		if r.Fix.Kind == FixKindCommand {
			tasks = append(tasks, label+": run "+r.Fix.Command)
		} else {
			tasks = append(tasks, label+": "+r.Fix.AgentTask)
		}
	}
	r.Evidence = strings.Join(evidence, "; ")
	if len(tasks) > 0 {
		r.Recommendation = "Give every listed Linear team its own stored key, and the states and labels its entry names."
	}
	if len(tasks) > 1 {
		r.Fix = agentTaskFix(strings.Join(tasks, " "))
	}
	return r
}

func teamFix(c Check, f Facts, team TeamInventory, result Result) *Fix {
	entry := "the " + team.Team.Key + " entry of trackerConfig.linear.teams in .boss-skills.json"
	listing := team.StateListing
	if c.ID == "tracker-labels" {
		listing = team.LabelListing
	}
	storeKey := "boss repo update " + shellQuotePath(f.RepoID) + " --tracker-key-stdin " + team.Team.KeyEnv
	if team.Team.KeyEnv == trackerkey.DefaultName {
		storeKey = "boss init --merge --linear-key-stdin"
	}
	switch {
	case !team.HasKey, listing.ErrorClass == "unauthorized", listing.ErrorClass == "forbidden":
		return commandFix(storeKey)
	case team.TeamError != "":
		return agentTaskFix("Store a key that can see this team with " + storeKey + ", or correct " + entry + ".")
	case result.Status == StatusMissing && c.ID == "tracker-labels":
		return agentTaskFix(fmt.Sprintf("Create the missing labels in this Linear team, or set labels.<role> in %s to the real label name with exact case and merge that to %s.", entry, f.Tracker.BaseBranch))
	case result.Status == StatusMissing:
		return agentTaskFix(fmt.Sprintf("Set states.<role> in %s to an existing state with exact case, then commit and merge to %s. States are never created.", entry, f.Tracker.BaseBranch))
	}
	return result.Fix
}
