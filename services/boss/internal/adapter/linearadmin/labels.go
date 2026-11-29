package linearadmin

import (
	"context"
	"strings"
)

var PipelineLabelRoles = []string{"agentBuild", "needsHuman", "agentPlan", "agentQuestion", "epic"}

var PipelineLabelDefaults = map[string]string{
	"agentBuild":    "agent-build",
	"needsHuman":    "needs-human",
	"agentPlan":     "agent-plan",
	"agentQuestion": "agent-question",
	"epic":          "epic",
}

func ResolveTeam(teams []Team, name, key string) (Team, bool) {
	name = strings.TrimSpace(name)
	key = strings.TrimSpace(key)
	if name == "" && key == "" {
		if len(teams) == 1 {
			return teams[0], true
		}
		return Team{}, false
	}
	if name != "" {
		for _, t := range teams {
			if strings.EqualFold(strings.TrimSpace(t.Name), name) {
				return t, true
			}
		}
	}
	if key != "" {
		for _, t := range teams {
			if strings.EqualFold(strings.TrimSpace(t.Key), key) {
				return t, true
			}
		}
	}
	if name != "" {
		for _, t := range teams {
			if strings.EqualFold(strings.TrimSpace(t.Key), name) || strings.TrimSpace(t.ID) == name {
				return t, true
			}
		}
	}
	return Team{}, false
}

func MissingLabels(found []Label, want []string) []string {
	var missing []string
	seen := make(map[string]bool, len(want))
	for _, name := range want {
		if strings.TrimSpace(name) == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		if !hasLabelFold(found, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

func hasLabelFold(labels []Label, want string) bool {
	for _, l := range labels {
		if strings.EqualFold(l.Name, want) {
			return true
		}
	}
	return false
}

type CreateOutcome struct {
	Requested string
	Label     *Label
	Class     string
}

func CreateMissing(ctx context.Context, admin Admin, teamID string, names []string) []CreateOutcome {
	if len(names) == 0 {
		return nil
	}
	outcomes := make([]CreateOutcome, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			outcomes = append(outcomes, CreateOutcome{
				Requested: name,
				Class:     ErrorClass(err, "canceled"),
			})
			continue
		}
		label, err := admin.CreateLabel(ctx, teamID, name)
		if err != nil {
			outcomes = append(outcomes, CreateOutcome{
				Requested: name,
				Class:     ErrorClass(err, "request failed"),
			})
			continue
		}
		created := label
		outcomes = append(outcomes, CreateOutcome{
			Requested: name,
			Label:     &created,
		})
	}
	return outcomes
}
