package repo

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestRepoUpdateMarkFlags_Sessions_AC306314: each mark flag reaches the request
// only when passed, an empty value is sent as present-empty (back to the
// default), and a colour value or unknown name is refused with the names.
func TestRepoUpdateMarkFlags_Sessions_AC306314(t *testing.T) {
	t.Parallel()
	build := func(t *testing.T, args ...string) (*pb.UpdateRepoRequest, error) {
		t.Helper()
		cmd := repoUpdateSubcommand(t)
		if err := cmd.Flags().Parse(args); err != nil {
			t.Fatalf("parse flags: %v", err)
		}
		return buildRepoUpdateRequest(cmd, "repo-1")
	}

	req, err := build(t, "--mark-color", "pink", "--mark-icon", "key")
	if err != nil || req.GetMarkColor() != "pink" || req.GetMarkIcon() != "key" {
		t.Fatalf("set: request %v, error %v", req, err)
	}
	req, err = build(t, "--mark-color=")
	if err != nil || req.MarkColor == nil || req.GetMarkColor() != "" || req.MarkIcon != nil {
		t.Fatalf("clear: request %v, error %v; want only a present empty colour", req, err)
	}
	req, err = build(t, "--name", "renamed")
	if err != nil || req.MarkColor != nil || req.MarkIcon != nil {
		t.Fatalf("not passed: request %v, error %v; want no mark fields", req, err)
	}
	for flag, value := range map[string]string{"--mark-color": "#ff0000", "--mark-icon": "rocket"} {
		if _, err := build(t, flag, value); err == nil || !strings.Contains(err.Error(), "or an empty string for the default") {
			t.Errorf("%s %s: error = %v, want the accepted names", flag, value, err)
		}
	}
}

// TestRepoShowMark_Sessions_AC306314: `boss repo show` names the mark in use,
// says when it is the default one, and reports the stored names in JSON.
func TestRepoShowMark_Sessions_AC306314(t *testing.T) {
	for _, tc := range []struct {
		name        string
		color, icon string
		wantText    string
	}{
		{name: "default", wantText: "Mark:                   sky tag (default)"},
		{name: "chosen", color: "pink", icon: "key", wantText: "Mark:                   pink key\n"},
		{name: "one half", icon: "key", wantText: "Mark:                   sky key\n"},
	} {
		r := &pb.Repo{Id: "repo-1", DisplayName: "web", OriginUrl: "git@github.com:acme/web.git", MarkColor: tc.color, MarkIcon: tc.icon}
		show := func(args ...string) string {
			g := New(func(*cobra.Command) (Client, error) { return repoReadClient{repos: []*pb.Repo{r}}, nil }, Options{})
			cmd := g.RepoCommand()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(append([]string{"show", "repo-1"}, args...))
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			return out.String()
		}
		if text := show(); !strings.Contains(text, tc.wantText) {
			t.Errorf("%s: text output lacks %q:\n%s", tc.name, tc.wantText, text)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(show("--json")), &result); err != nil {
			t.Fatal(err)
		}
		if result["markColor"] != tc.color || result["markIcon"] != tc.icon {
			t.Errorf("%s: json mark = %v/%v", tc.name, result["markColor"], result["markIcon"])
		}
	}
}
