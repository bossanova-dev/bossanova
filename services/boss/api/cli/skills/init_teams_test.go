package skills

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const severalTeamsConfig = `{"trackerConfig":{"linear":{"teams":[{"team":"Issues","teamKey":"ISS","apiKeyEnv":"ISSUES_LINEAR_API_KEY"},{"team":"Grows","teamKey":"GRO","apiKeyEnv":"GROWS_LINEAR_API_KEY"}]}}}` + "\n"

func TestInitMergeKeepsAListOfTeams(t *testing.T) {
	for _, tc := range []struct {
		name, team string
		says       string
		refused    bool
	}{
		{name: "no --team", says: "ISS, GRO"},
		{name: "a listed key", team: "gro", says: "ISS, GRO"},
		{name: "a listed name", team: "Issues", says: "ISS, GRO"},
		{name: "another team", team: "Example", says: `"Example" is not one of the Linear teams`, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newTestGroup()
			f := newFakeLinear().withoutLabel("epic")
			dir := t.TempDir()
			writeFixture(t, dir, map[string]string{ConfigFilename: severalTeamsConfig})
			var out bytes.Buffer
			err := g.runInit(&out, dir, false, initOptions{mapRoles: true, linear: f.admin(t), mergeExisting: true, createLabels: true, team: tc.team})
			said := out.String()
			if err != nil {
				said = err.Error()
			}
			if (err != nil) != tc.refused || !strings.Contains(said, tc.says) {
				t.Errorf("err = %v, output:\n%s\nwant refused = %v, saying %q", err, out.String(), tc.refused, tc.says)
			}
			if tc.refused && strings.Contains(said, "\n") {
				t.Errorf("the refusal is not one line: %q", said)
			}
			data, err := os.ReadFile(filepath.Join(dir, ConfigFilename))
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != severalTeamsConfig {
				t.Errorf("config changed:\n%s", data)
			}
			if f.createCalls != 0 {
				t.Errorf("%d labels created in a workspace the config does not single out", f.createCalls)
			}
		})
	}
}

func TestInitInterviewAsksForNoTeamWhenSeveralAreListed(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{ConfigFilename: severalTeamsConfig})
	g := newTestGroup()
	g.initNewLinearAdmin = func(string) linearAdmin {
		t.Error("a workspace was opened")
		return nil
	}
	var out bytes.Buffer
	iv := &initInterview{group: g, p: &scriptedPrompter{t: t, out: &out}, repoDir: dir, linearKey: "fake-key"}
	if err := iv.askTeam(); err != nil || iv.team.ID != "" || iv.opts.team != "" {
		t.Errorf("askTeam = %v with team %q, flag %q; want none chosen", err, iv.team.ID, iv.opts.team)
	}
	if !strings.Contains(out.String(), "ISS, GRO") {
		t.Errorf("output does not name the listed teams: %q", out.String())
	}
	iv.opts.team = "Example"
	if err := iv.askTeam(); err == nil {
		t.Error("a --team outside the list was accepted")
	}
}
