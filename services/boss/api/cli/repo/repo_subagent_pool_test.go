package repo

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// TestRepoUpdateSubagentPoolFlag: --subagent-pool is registered and reaches the
// request only when it was passed, so an unset flag leaves the default alone
// and an explicit empty value (the way to clear it) is sent as present-empty.
func TestRepoUpdateSubagentPoolFlag(t *testing.T) {
	t.Parallel()
	build := func(t *testing.T, args ...string) *pb.UpdateRepoRequest {
		t.Helper()
		cmd := repoUpdateSubcommand(t)
		if cmd.Flags().Lookup("subagent-pool") == nil {
			t.Fatal("boss repo update has no --subagent-pool flag")
		}
		if err := cmd.Flags().Parse(args); err != nil {
			t.Fatalf("parse flags: %v", err)
		}
		req, err := buildRepoUpdateRequest(cmd, "repo-1")
		if err != nil {
			t.Fatalf("buildRepoUpdateRequest: %v", err)
		}
		return req
	}

	if req := build(t, "--subagent-pool", "zai"); req.DefaultSubagentPool == nil || req.GetDefaultSubagentPool() != "zai" {
		t.Errorf("--subagent-pool zai: DefaultSubagentPool = %v, want zai", req.DefaultSubagentPool)
	}
	if req := build(t, "--subagent-pool="); req.DefaultSubagentPool == nil || req.GetDefaultSubagentPool() != "" {
		t.Errorf("--subagent-pool=: DefaultSubagentPool = %v, want present and empty", req.DefaultSubagentPool)
	}
	if req := build(t, "--name", "renamed"); req.DefaultSubagentPool != nil {
		t.Errorf("flag not passed: DefaultSubagentPool = %q, want nil", req.GetDefaultSubagentPool())
	}
}

// TestRepoShowDefaultSubagentPool: `boss repo show` reports a repo's default
// pool in text and JSON, and says "none" when it has no default.
func TestRepoShowDefaultSubagentPool(t *testing.T) {
	for pool, wantText := range map[string]string{"zai": "Subagent pool:          zai", "": "Subagent pool:          none"} {
		r := &pb.Repo{Id: "repo-1", DisplayName: "demo", DefaultSubagentPool: pool}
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
		if text := show(); !strings.Contains(text, wantText) {
			t.Errorf("pool %q: text output lacks %q:\n%s", pool, wantText, text)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(show("--json")), &result); err != nil {
			t.Fatal(err)
		}
		if result["defaultSubagentPool"] != pool {
			t.Errorf("pool %q: json defaultSubagentPool = %v", pool, result["defaultSubagentPool"])
		}
	}
}
