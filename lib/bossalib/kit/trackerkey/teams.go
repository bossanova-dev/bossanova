package trackerkey

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Team is one entry of a checkout's trackerConfig.linear.teams.
type Team struct {
	// Name and Key are the Linear team's name and its ticket prefix, "" when
	// the entry does not say.
	Name, Key string
	// KeyEnv names the variable that holds the team's API key. It is "" when
	// the entry names none or one that is not a tracker key variable.
	KeyEnv string
}

// String names the team for a message.
func (t Team) String() string {
	if t.Name == "" {
		return "Linear team " + t.Key
	}
	return "Linear team " + t.Key + " (" + t.Name + ")"
}

// ReadTeams returns the Linear teams that the checkout at dir lists, in order.
// It returns none for a one-team checkout and for a config it cannot read: the
// skills report a broken config, and it must not stop a session or a gate.
func ReadTeams(dir string) []Team {
	if dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, ".boss-skills.json"))
	if err != nil {
		return nil
	}
	return ParseTeams(data)
}

// ParseTeams is ReadTeams for a config already read. A malformed entry is kept
// with the fields that could be read, so a config that lists teams is never
// taken for a one-team config.
func ParseTeams(config []byte) []Team {
	var doc struct {
		TrackerConfig struct {
			Linear struct {
				Teams []json.RawMessage `json:"teams"`
			} `json:"linear"`
		} `json:"trackerConfig"`
	}
	// A field of the wrong type leaves the others decoded.
	_ = json.Unmarshal(config, &doc)
	entries := doc.TrackerConfig.Linear.Teams
	teams := make([]Team, 0, len(entries))
	for _, raw := range entries {
		var entry struct {
			Team      string `json:"team"`
			TeamKey   string `json:"teamKey"`
			APIKeyEnv string `json:"apiKeyEnv"`
		}
		_ = json.Unmarshal(raw, &entry)
		if !IsVariable(entry.APIKeyEnv) {
			entry.APIKeyEnv = ""
		}
		teams = append(teams, Team{Name: strings.TrimSpace(entry.Team), Key: strings.TrimSpace(entry.TeamKey), KeyEnv: entry.APIKeyEnv})
	}
	return teams
}

// TeamForTicket returns the team whose key is the prefix of a ticket id such as
// ISS-12.
func TeamForTicket(teams []Team, id string) (Team, bool) {
	prefix, _, _ := strings.Cut(strings.TrimSpace(id), "-")
	for _, team := range teams {
		if prefix != "" && strings.EqualFold(team.Key, prefix) {
			return team, true
		}
	}
	return Team{}, false
}

// TeamKeys joins the ticket prefixes of teams for a message.
func TeamKeys(teams []Team) string {
	keys := make([]string, 0, len(teams))
	for _, team := range teams {
		keys = append(keys, team.Key)
	}
	return strings.Join(keys, ", ")
}
