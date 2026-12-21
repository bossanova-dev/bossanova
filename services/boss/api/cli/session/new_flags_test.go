package session

import (
	"testing"

	"github.com/spf13/cobra"
)

func poolCmd(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "new"}
	cmd.Flags().String("pool", "", "")
	cmd.Flags().String("subagent-pool", "", "")
	cmd.Flags().String("account", "", "")
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// TestPoolFlags_Accounts_AC301512: --pool and --subagent-pool reach the request
// by presence; --pool excludes --account and needs a name; neither is accepted
// where no daemon can bind them (the interactive picker path).
func TestPoolFlags_Accounts_AC301512(t *testing.T) {
	pool, sub, err := poolFlags(poolCmd(t, "--pool", "zai", "--subagent-pool", "anthropic"), true)
	if err != nil || pool == nil || *pool != "zai" || sub == nil || *sub != "anthropic" {
		t.Fatalf("pool %v, subagent %v, err %v", pool, sub, err)
	}
	pool, sub, err = poolFlags(poolCmd(t, "--subagent-pool="), true)
	if err != nil || pool != nil || sub == nil || *sub != "" {
		t.Fatalf("an explicit empty --subagent-pool must be present and empty: %v %v %v", pool, sub, err)
	}
	pool, sub, err = poolFlags(poolCmd(t), true)
	if err != nil || pool != nil || sub != nil {
		t.Fatalf("no flags must stay unset: %v %v %v", pool, sub, err)
	}
	for name, tc := range map[string]struct {
		args           []string
		nonInteractive bool
	}{
		"empty --pool":          {[]string{"--pool="}, true},
		"--pool with --account": {[]string{"--pool", "zai", "--account", "a"}, true},
		"interactive path":      {[]string{"--subagent-pool", "zai"}, false},
	} {
		if _, _, err := poolFlags(poolCmd(t, tc.args...), tc.nonInteractive); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
}

// TestNewDetachRequestCarriesPools_Accounts_AC301512: the pools survive into the
// CreateSession request the daemon reads.
func TestNewDetachRequestCarriesPools_Accounts_AC301512(t *testing.T) {
	zai, anth := "zai", "anthropic"
	req := newDetachRequest(newSessionOpts{Pool: &zai, SubagentPool: &anth})
	if req.Pool == nil || req.GetPool() != "zai" || req.SubagentPool == nil || req.GetSubagentPool() != "anthropic" {
		t.Fatalf("request pool = %v, subagent_pool = %v", req.Pool, req.SubagentPool)
	}
	if req := newDetachRequest(newSessionOpts{}); req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("unset pools must stay unset, got %v %v", req.Pool, req.SubagentPool)
	}
}
