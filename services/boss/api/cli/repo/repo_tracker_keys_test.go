package repo

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/adapter/cloudrpc"
	"github.com/recurser/boss/internal/adapter/repotest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	fakeNamedKey  = "fake-named-key-value"
	issuesKeyName = "ISSUES_LINEAR_API_KEY"
)

func runRepoCommand(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newTestGroup().RepoCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func newRepoDaemon(t *testing.T) *repotest.RepoFake {
	t.Helper()
	d := repotest.New(t)
	t.Setenv("BOSS_SOCKET", d.SocketPath())
	d.AddRepo(&pb.Repo{Id: "repo-1", DisplayName: "demo", TrackerKeyNames: []string{"GROWS_LINEAR_API_KEY"}})
	return d
}

func TestRepoUpdateTrackerKeyFromStdin(t *testing.T) {
	d := newRepoDaemon(t)
	out, err := runRepoCommand(t, "  "+fakeNamedKey+"\n", "update", "repo-1", "--tracker-key-stdin", issuesKeyName, "--clear-tracker-key", "GROWS_LINEAR_API_KEY")
	if err != nil {
		t.Fatal(err)
	}
	calls := d.UpdateRepoCalls()
	if len(calls) != 1 || len(calls[0].GetTrackerKeyUpdates()) != 2 {
		t.Fatalf("update calls = %d, want one with two key updates", len(calls))
	}
	got := map[string]*pb.SecretUpdate{}
	for _, u := range calls[0].GetTrackerKeyUpdates() {
		got[u.GetName()] = u.GetKey()
	}
	if set := got[issuesKeyName]; set.GetAction() != pb.SecretAction_SECRET_ACTION_SET || set.GetValue() != fakeNamedKey {
		t.Fatal("the key was not sent trimmed as a SET")
	}
	if got["GROWS_LINEAR_API_KEY"].GetAction() != pb.SecretAction_SECRET_ACTION_CLEAR {
		t.Fatal("the other key was not cleared")
	}
	if strings.Contains(out, fakeNamedKey) || !strings.Contains(out, issuesKeyName) || strings.Contains(out, "GROWS_LINEAR_API_KEY") {
		t.Fatalf("output must list the stored names and no value:\n%s", out)
	}

	text, err := runRepoCommand(t, "", "show", "repo-1")
	if err != nil || !strings.Contains(text, issuesKeyName) {
		t.Fatalf("show does not list the name (err %v):\n%s", err, text)
	}
	raw, err := runRepoCommand(t, "", "show", "repo-1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var shown struct {
		TrackerKeyNames []string `json:"trackerKeyNames"`
	}
	if err := json.Unmarshal([]byte(raw), &shown); err != nil || !slices.Equal(shown.TrackerKeyNames, []string{issuesKeyName}) {
		t.Fatalf("show --json names = %v (err %v)", shown.TrackerKeyNames, err)
	}
}

func TestRepoUpdateRefusesBadTrackerKeys(t *testing.T) {
	const pasted = "lin_api_fake_pasted"
	for _, tc := range []struct {
		name, stdin string
		args        []string
	}{
		{"pasted key as name", fakeNamedKey, []string{"--tracker-key-stdin", pasted}},
		{"pasted key to clear", "", []string{"--clear-tracker-key", pasted}},
		{"the default key", fakeNamedKey, []string{"--tracker-key-stdin", "LINEAR_API_KEY"}},
		{"empty stdin", " \n", []string{"--tracker-key-stdin", issuesKeyName}},
		{"two lines", fakeNamedKey + "\nmore", []string{"--tracker-key-stdin", issuesKeyName}},
		{"set and clear one name", fakeNamedKey, []string{"--tracker-key-stdin", issuesKeyName, "--clear-tracker-key", issuesKeyName}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newRepoDaemon(t)
			out, err := runRepoCommand(t, tc.stdin, append([]string{"update", "repo-1"}, tc.args...)...)
			if err == nil {
				t.Fatal("update succeeded")
			}
			if all := out + err.Error(); strings.Contains(all, pasted) || strings.Contains(all, fakeNamedKey) {
				t.Fatal("the refusal quotes key material")
			}
			if len(d.UpdateRepoCalls()) != 0 {
				t.Fatal("a refused update reached the daemon")
			}
		})
	}
}

func TestRepoUpdateReportsAKeyTheDaemonIgnored(t *testing.T) {
	value := fakeNamedKey
	req := &pb.UpdateRepoRequest{TrackerKeyUpdates: []*pb.TrackerKeyUpdate{{Name: issuesKeyName, Key: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: &value}}}}
	if err := checkTrackerKeysStored(req, &pb.Repo{}); err == nil || !strings.Contains(err.Error(), issuesKeyName) {
		t.Fatalf("err = %v, want one naming the key", err)
	}
	if err := checkTrackerKeysStored(req, &pb.Repo{TrackerKeyNames: []string{issuesKeyName}}); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteRepoUpdateRefusesTrackerKeys(t *testing.T) {
	c := cloudrpc.NewRemote("https://bosso.invalid", "token", nil)
	_, err := c.UpdateRepo(t.Context(), &pb.UpdateRepoRequest{Id: "r", TrackerKeyUpdates: []*pb.TrackerKeyUpdate{{Name: issuesKeyName}}})
	if err == nil || !strings.Contains(err.Error(), "named tracker keys") {
		t.Fatalf("err = %v, want a refusal rather than a dropped key", err)
	}
}

func TestProjectExportHasNoNamedTrackerKey_Repos_AC309204(t *testing.T) {
	f := newProjectFixture(t)
	if _, err := runRepoCommand(t, fakeNamedKey, "update", "repo-1", "--tracker-key-stdin", issuesKeyName); err != nil {
		t.Fatal(err)
	}
	t.Setenv(issuesKeyName, fakeNamedKey)
	stdout, stderr, err := f.run(t)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout+stderr, fakeNamedKey) {
		t.Fatal("the export carries a named key's value")
	}
	decodeExport(t, stdout)
}
