package setupcheck

import (
	"fmt"
	"slices"
	"strings"
)

type TrackerTeam struct{ ID, Name, Key string }
type TrackerLabel struct {
	Kind string `json:"kind"`
	Role string `json:"role"`
	Name string `json:"name"`
}
type TrackerListing struct {
	Names          []string
	Read           bool
	Op, ErrorClass string
}
type TrackerInventory struct {
	States map[string]string
	Labels []TrackerLabel
	HasKey bool
	// KeyWithheld says why the stored Linear key may be sent to no host, so
	// nothing was listed. Empty when it may.
	KeyWithheld                string
	TeamError                  string
	StateListing, LabelListing TrackerListing
}

func evaluateTrackerInventory(c Check, f Facts) Result {
	if len(f.Tracker.Teams) > 0 && f.Repo.TrackerReadiness == "ready" {
		return evaluateTrackerTeams(c, f)
	}
	r := baseResult(c)
	if inventoryPrerequisite(&r, f) {
		return r
	}
	inventory := f.Tracker.Inventory
	listing := inventory.StateListing
	if c.ID == "tracker-labels" {
		listing = inventory.LabelListing
	}
	if !listing.Read || listing.ErrorClass != "" {
		r.Status = StatusBlocked
		r.Evidence = nonEmpty(listing.Op, "tracker listing") + ": " + nonEmpty(listing.ErrorClass, "reader unavailable")
		r.Recommendation = "Restore tracker access and re-run boss init check."
		r.Fix = agentTaskFix("Re-run boss init check once the tracker is reachable; a truncated listing has more than one page: " + listing.Op + ".")
		if listing.ErrorClass == "unauthorized" || listing.ErrorClass == "forbidden" {
			r.Fix = commandFix("boss init --merge --linear-key-stdin")
		}
		return r
	}
	var required []TrackerLabel
	if c.ID == "tracker-states" {
		for _, role := range []string{"unplanned", "planned", "inProgress", "inReview"} {
			required = append(required, TrackerLabel{Role: role, Name: inventory.States[role]})
		}
	} else {
		required = inventory.Labels
	}
	if len(required) == 0 {
		r.Status = StatusBlocked
		r.Evidence = "resolver omitted required tracker labels"
		r.Recommendation = "Repair the skill-config resolver."
		r.Fix = agentTaskFix("Repair the tracker labels returned by the skill-config resolver and re-run boss init check.")
		return r
	}
	names := slices.Clone(listing.Names)
	slices.Sort(names)
	var missing, found []string
	caseMismatch := false
	for _, label := range required {
		description := label.Role + "=" + label.Name
		matched, folded := trackerNameMatch(names, label.Name, f.Repo.Tracker == "github")
		if matched {
			found = append(found, description)
			continue
		}
		if folded != "" {
			description += " (case match: " + folded + ")"
			caseMismatch = true
		}
		missing = append(missing, description)
	}
	if len(missing) == 0 {
		r.Status = StatusOK
		r.Evidence = strings.Join(found, ", ")
		return r
	}
	r.Status = StatusMissing
	r.Evidence = "missing: " + strings.Join(missing, ", ") + "; available: " + strings.Join(names, ", ")
	r.Recommendation = "Align configured tracker roles with the available names."
	switch {
	case f.Repo.Tracker == "github":
		r.Fix = commandFix("boss init --merge --tracker github --create-labels")
	case c.ID == "tracker-states":
		r.Fix = agentTaskFix(fmt.Sprintf("Set trackerConfig.linear.states.<role> in .boss-skills.json to an existing state with exact case, then commit and merge to %s. States are never created.", f.Tracker.BaseBranch))
	case caseMismatch:
		r.Fix = agentTaskFix(fmt.Sprintf("Set trackerConfig.linear.labels.<role> in .boss-skills.json to the real label name with exact case, then commit and merge to %s. Create any remaining missing labels with boss init --merge --tracker linear --create-labels and LINEAR_API_KEY set to the repo's key in the environment.", f.Tracker.BaseBranch))
	default:
		r.Fix = agentTaskFix("Run boss init --merge --tracker linear --create-labels with LINEAR_API_KEY set to the repo's Linear key in the environment.")
	}
	return r
}

func inventoryPrerequisite(r *Result, f Facts) bool {
	r.Status = StatusBlocked
	r.Recommendation = "Configure tracker access before checking its states and labels."
	switch {
	case !f.RepoRegistered || f.RepoUnreadable != "":
		r.Evidence = nonEmpty(f.RepoUnreadable, "checkout is not registered with bossd")
		r.Fix = commandFix(registerRepoCommand(f.WorkspacePath))
	case f.Repo.ResolverError != "":
		r.Evidence = "skill-config resolver: " + f.Repo.ResolverError
		r.Fix = agentTaskFix("Repair Node.js and .boss-skills.json resolver errors and re-run boss init check.")
	case f.Repo.TrackerReadiness == "unconfigured" || (f.Repo.Tracker != "linear" && f.Repo.Tracker != "github"):
		r.Evidence = "no tracker is configured; see tracker-chosen"
		r.Fix = commandFix("boss init")
	case f.Repo.Tracker == "linear" && f.Tracker.Inventory.KeyWithheld != "":
		r.Evidence = f.Tracker.Inventory.KeyWithheld
		if !f.Repo.IsTrusted {
			r.Fix = commandFix("boss repo update " + shellQuotePath(f.RepoID) + " --trusted")
		} else {
			r.Fix = agentTaskFix("Set trackerConfig.linear.apiUrl in the registered checkout's .boss-skills.json to an https URL without userinfo, or remove it to use Linear.")
		}
	case f.Repo.Tracker == "linear" && (f.Repo.TrackerReadiness == "needs-team" || f.Repo.TrackerTeam == ""):
		r.Evidence = "no team; see tracker-team"
		r.Fix = agentTaskFix("Configure the tracker team with boss init --merge --team <name>.")
	case f.Repo.Tracker == "linear" && !f.Tracker.Inventory.HasKey:
		r.Evidence = "no Linear API key stored for this repository"
		r.Fix = commandFix("boss init --merge --linear-key-stdin")
	case f.Tracker.Inventory.TeamError != "":
		r.Evidence = f.Tracker.Inventory.TeamError
		r.Fix = agentTaskFix("Run boss init --merge --team <name> or configure a Linear key with access to the configured team.")
	default:
		return false
	}
	return true
}

func trackerNameMatch(names []string, want string, ignoreCase bool) (bool, string) {
	folded := ""
	for _, name := range names {
		if name == "" {
			continue
		}
		if name == want || (ignoreCase && strings.EqualFold(name, want)) {
			return true, ""
		}
		if strings.EqualFold(name, want) {
			folded = name
		}
	}
	return false, folded
}
