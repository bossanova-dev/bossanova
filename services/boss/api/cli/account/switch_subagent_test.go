package account

import (
	"bytes"
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func runSwitch(t *testing.T, args ...string) (*switchStub, string, error) {
	t.Helper()
	sw := findSwitchSubcommand(t)
	if err := sw.ParseFlags(args); err != nil {
		t.Fatalf("parse flags: %v", err)
	}
	// Positionals are what cobra leaves after the flags: the session, then the
	// optional account.
	session, accountArgs := sw.Flags().Arg(0), []string(nil)
	if sw.Flags().NArg() > 1 {
		accountArgs = sw.Flags().Args()[1:]
	}
	stub := &switchStub{resp: &pb.SwitchSessionAgentAccountResponse{NoticeText: "subagents run on pool deepseek; the chat restarted to apply it"}}
	var out bytes.Buffer
	sw.SetOut(&out)
	sw.SetContext(context.Background())
	err := accountSwitch(sw, stub, session, accountArgs...)
	return stub, out.String(), err
}

// TestAccountSwitchSubagentPool_Accounts_AC301521: --subagent-pool moves only
// the subagent pool: the request carries the pool and no main account, "same"
// is the explicit main pool, and the operator is told the chat restarts. The
// account argument is left out; "keep" still works in its place.
func TestAccountSwitchSubagentPool_Accounts_AC301521(t *testing.T) {
	stub, out, err := runSwitch(t, "sess-1", "--subagent-pool", "deepseek")
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if stub.req.SubagentPool == nil || stub.req.GetSubagentPool() != "deepseek" || stub.req.GetAccountId() != "" {
		t.Fatalf("request = %+v, want subagent_pool=deepseek and no account", stub.req)
	}
	if !strings.Contains(out, "restart") {
		t.Errorf("output %q must say the chat restarts", out)
	}

	stub, _, err = runSwitch(t, "sess-1", "--subagent-pool", "same")
	if err != nil || stub.req.SubagentPool == nil || stub.req.GetSubagentPool() != "" {
		t.Fatalf("same must send a present, empty pool: %+v, %v", stub.req, err)
	}

	stub, _, err = runSwitch(t, "sess-1", "keep", "--subagent-pool", "deepseek")
	if err != nil || stub.req.GetSubagentPool() != "deepseek" || stub.req.GetAccountId() != "" {
		t.Fatalf("keep must stay an alias for leaving the account out: %+v, %v", stub.req, err)
	}
}

// TestAccountSwitchSubagentPoolRefusals_Accounts_AC301521: an account that
// would be taken for a main switch, or a bare "keep", is refused before any
// request is sent.
func TestAccountSwitchSubagentPoolRefusals_Accounts_AC301521(t *testing.T) {
	for name, args := range map[string][]string{
		"an account beside the pool":      {"sess-1", "work", "--subagent-pool", "deepseek"},
		"keep without the flag":           {"sess-1", "keep"},
		"no account and no flag":          {"sess-1"},
		"the pool flag before an account": {"--subagent-pool", "deepseek", "sess-1", "work"},
		"an empty pool":                   {"sess-1", "keep", "--subagent-pool", ""},
	} {
		stub, _, err := runSwitch(t, args...)
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
		if stub.req != nil {
			t.Errorf("%s: a request was sent: %+v", name, stub.req)
		}
	}
}

// TestAccountSwitchWithoutPoolFlagIsUnchanged_Accounts_AC301521: the existing
// account switch sends no subagent_pool.
func TestAccountSwitchWithoutPoolFlagIsUnchanged_Accounts_AC301521(t *testing.T) {
	stub, _, err := runSwitch(t, "sess-1", "work")
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if stub.req.SubagentPool != nil || stub.req.GetAccountId() != "work" {
		t.Fatalf("request = %+v", stub.req)
	}
}
