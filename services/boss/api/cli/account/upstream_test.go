package account

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type addCapture struct {
	Client
	req *pb.AddAgentAccountRequest
}

func (c *addCapture) AddAgentAccount(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
	c.req = req
	return &pb.AgentAccount{Id: "acct-1"}, nil
}

func runUpstreamAdd(t *testing.T, remote string, args ...string) (*addCapture, error) {
	t.Helper()
	capture := &addCapture{}
	root := New(func(*cobra.Command) (Client, error) { return capture, nil }, nil,
		func(*cobra.Command) string { return remote }, func(*cobra.Command) string { return "" }, nil)
	root.SetArgs(append([]string{"add", "claude"}, args...))
	root.SetIn(strings.NewReader("sk-vendor-key\n"))
	var out strings.Builder
	root.SetOut(&out)
	root.SetErr(&out)
	return capture, root.ExecuteContext(context.Background())
}

func TestAccountAddUpstreamSendsTheProfileAsTheCredential_Accounts_AC301501(t *testing.T) {
	capture, err := runUpstreamAdd(t, "", "--label", "ds1", "--upstream", "deepseek",
		"--base-url", "https://api.deepseek.com/anthropic", "--model-map", "default=deepseek-v4-flash,opus=deepseek-v4-pro", "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	if capture.req == nil || capture.req.GetProvider() != "claude" || capture.req.GetLabel() != "ds1" {
		t.Fatalf("AddAgentAccount request = %+v, want a claude ds1 add", capture.req)
	}
	profile, err := agentcred.ParseUpstreamProfile(capture.req.GetCredential())
	if err != nil {
		t.Fatalf("credential is not a valid profile: %v", err)
	}
	if profile.Name != "deepseek" || profile.APIKey.Reveal() != "sk-vendor-key" || profile.Scheme != agentcred.AuthSchemeBearer ||
		profile.Models != (agentcred.ModelMap{Default: "deepseek-v4-flash", Opus: "deepseek-v4-pro"}) {
		t.Fatalf("profile = %+v, want the flags' values", profile)
	}
}

func TestAccountAddUpstreamRefusesRemoteAndBadInput(t *testing.T) {
	base := []string{"--label", "ds1", "--upstream", "deepseek", "--base-url", "https://api.deepseek.com/anthropic", "--token-stdin"}
	for _, tc := range []struct {
		name   string
		remote string
		args   []string
		want   string
	}{
		{"remote daemon", "https://orchestrator.example", append(base, "--model-map", "default=m"), "--remote"},
		{"missing default model", "", append(base, "--model-map", "opus=m"), "default model"},
		{"unknown family", "", append(base, "--model-map", "default=m,turbo=t"), "turbo"},
		{"plain http", "", []string{"--label", "ds1", "--upstream", "deepseek", "--base-url", "http://api.deepseek.com", "--token-stdin", "--model-map", "default=m"}, "https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture, err := runUpstreamAdd(t, tc.remote, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("add error = %v, want it to mention %q", err, tc.want)
			}
			if capture.req != nil {
				t.Fatal("a refused add still reached the daemon")
			}
		})
	}
}

// Without --upstream the key would be read as a Claude setup token and sent to
// Anthropic, so the endpoint flags never stand alone.
func TestAccountAddRefusesUpstreamFlagsWithoutUpstream_Accounts_AC301501(t *testing.T) {
	for _, flags := range [][]string{
		{"--base-url", "https://api.deepseek.com/anthropic"},
		{"--auth-scheme", "x_api_key"},
		{"--model-map", "default=deepseek-chat"},
	} {
		t.Run(flags[0], func(t *testing.T) {
			capture, err := runUpstreamAdd(t, "", append([]string{"--label", "ds1", "--token", "sk-vendor-key"}, flags...)...)
			if err == nil || !strings.Contains(err.Error(), "--upstream") {
				t.Fatalf("add error = %v, want a refusal naming --upstream", err)
			}
			if capture.req != nil {
				t.Fatal("the key reached the daemon as a Claude token")
			}
		})
	}
}
