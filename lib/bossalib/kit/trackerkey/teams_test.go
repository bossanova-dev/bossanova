package trackerkey

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadTeams(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		want         []Team
	}{
		{"one team", `{"trackerConfig":{"linear":{"team":"Issues","teamKey":"ISS"}}}`, nil},
		{"not JSON", `{"trackerConfig":`, nil},
		{"not a list", `{"trackerConfig":{"linear":{"teams":"ISS"}}}`, nil},
		{
			"two teams beside a field of the wrong type",
			`{"adapters":7,"trackerConfig":{"linear":{"states":[],"teams":[{"team":"Issues","teamKey":" ISS ","apiKeyEnv":"ISSUES_LINEAR_API_KEY"},{"team":"Grows","teamKey":"GRO","apiKeyEnv":"LINEAR_API_KEY"}]}}}`,
			[]Team{{"Issues", "ISS", "ISSUES_LINEAR_API_KEY"}, {"Grows", "GRO", DefaultName}},
		},
		{
			"malformed entries stay listed, without a variable that is not a tracker key",
			`{"trackerConfig":{"linear":{"teams":[{"team":3,"teamKey":"ISS","apiKeyEnv":"PATH"},"GRO"]}}}`,
			[]Team{{"", "ISS", ""}, {}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := ReadTeams(dir); !slices.Equal(got, tc.want) {
				t.Fatalf("teams = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := append(ReadTeams(t.TempDir()), ReadTeams("")...); len(got) != 0 {
		t.Fatalf("no config: teams = %+v, want none", got)
	}
}

func TestTeamForTicket(t *testing.T) {
	teams := []Team{{Key: ""}, {Key: "ISS"}, {Key: "GRO"}}
	if team, ok := TeamForTicket(teams, " gro-7 "); !ok || team.Key != "GRO" {
		t.Errorf("gro-7 = %+v, %v; want GRO", team, ok)
	}
	for _, id := range []string{"UPL-1", "-1", ""} {
		if team, ok := TeamForTicket(teams, id); ok {
			t.Errorf("%q = %+v, want no team", id, team)
		}
	}
}
