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

func TestAccountAddUpstreamSendsTheRequestAsTheCredential_Accounts_AC301501(t *testing.T) {
	capture, err := runUpstreamAdd(t, "", "--label", "ds1", "--upstream", "deepseek",
		"--base-url", "https://api.deepseek.com/anthropic", "--model-map", "default=deepseek-v4-flash,opus=deepseek-v4-pro", "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	if capture.req == nil || capture.req.GetProvider() != "claude" || capture.req.GetLabel() != "ds1" {
		t.Fatalf("AddAgentAccount request = %+v, want a claude ds1 add", capture.req)
	}
	add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
	if err != nil {
		t.Fatalf("credential is not a valid add request: %v", err)
	}
	if add.Name != "deepseek" || add.APIKey.Reveal() != "sk-vendor-key" || add.BaseURL != "https://api.deepseek.com/anthropic" || add.NewPool ||
		add.Models != (agentcred.ModelMap{Default: "deepseek-v4-flash", Opus: "deepseek-v4-pro"}) {
		t.Fatalf("add request = %+v, want the flags' values", add)
	}
}

func TestAccountAddPresetFillsTheEndpointSchemeAndModelsAndNamesThePool(t *testing.T) {
	for _, preset := range agentcred.UpstreamPresets() {
		if preset.Name == agentcred.PresetCustom {
			continue
		}
		t.Run(preset.Name, func(t *testing.T) {
			capture, err := runUpstreamAdd(t, "", "--label", "k1", "--preset", preset.Name, "--token-stdin")
			if err != nil {
				t.Fatal(err)
			}
			add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
			if err != nil {
				t.Fatal(err)
			}
			if add.Name != preset.PoolName(preset.DefaultModel()) || add.BaseURL != preset.BaseURL || add.AuthScheme != preset.Scheme || add.Models != agentcred.SingleModel(preset.DefaultModel()) {
				t.Fatalf("request = %+v, want preset %s's pool name, endpoint, scheme and every tier on %s", add, preset.Name, preset.DefaultModel())
			}
		})
	}
}

func TestAccountAddPresetYieldsToExplicitFlags(t *testing.T) {
	capture, err := runUpstreamAdd(t, "", "--label", "k1", "--preset", "zai", "--upstream", "zai-work",
		"--model-map", "opus=glm-big", "--auth-scheme", "x_api_key", "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "zai-work" || add.AuthScheme != agentcred.AuthSchemeXAPIKey || add.Models.Opus != "glm-big" || add.Models.Default != "glm-5.4" {
		t.Fatalf("request = %+v, want the stated name, scheme and opus over the preset", add)
	}
}

// Adding a key to an existing pool names the pool and carries the key only; the
// daemon fills the rest from the pool.
func TestAccountAddToAnExistingPoolSendsNoEndpointOrModelMap(t *testing.T) {
	capture, err := runUpstreamAdd(t, "", "--label", "zai-2", "--upstream", "zai", "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "zai" || add.BaseURL != "" || add.AuthScheme != "" || add.Models != (agentcred.ModelMap{}) || add.NewPool {
		t.Fatalf("request = %+v, want the pool name and key only", add)
	}
}

func TestAccountAddNewPoolFlagIsSentToTheDaemon(t *testing.T) {
	capture, err := runUpstreamAdd(t, "", "--label", "k1", "--preset", "kimi", "--new-pool", "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
	if err != nil {
		t.Fatal(err)
	}
	if !add.NewPool {
		t.Fatal("--new-pool was not sent")
	}
}

func TestAccountAddRefusesAnUnknownPresetAndACustomPoolWithoutAName(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown preset":           {"--label", "k1", "--preset", "nonesuch", "--token-stdin"},
		"custom needs a pool name": {"--label", "k1", "--preset", "custom", "--base-url", "https://api.example.com/anthropic", "--model-map", "default=m", "--token-stdin"},
	} {
		t.Run(name, func(t *testing.T) {
			capture, err := runUpstreamAdd(t, "", args...)
			if err == nil {
				t.Fatal("add accepted")
			}
			if capture.req != nil {
				t.Fatal("a refused add reached the daemon")
			}
		})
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
		{"--new-pool"},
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

func addRequest(t *testing.T, args ...string) *agentcred.UpstreamAdd {
	t.Helper()
	capture, err := runUpstreamAdd(t, "", append([]string{"--label", "k1", "--token-stdin"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	add, err := agentcred.ParseUpstreamAdd(capture.req.GetCredential())
	if err != nil {
		t.Fatal(err)
	}
	return add
}

// A pool is a provider plus one model; --model routes every tier to it and the
// pool is named for it, so two models of one vendor never share a pool.
func TestAccountAddModelRoutesEveryTierAndNamesThePool(t *testing.T) {
	add := addRequest(t, "--preset", "openrouter", "--model", "z-ai/glm-5.4")
	if add.Models != agentcred.SingleModel("z-ai/glm-5.4") || add.Name != "openrouter-glm-5-4" || add.BaseURL != "https://openrouter.ai/api" {
		t.Fatalf("request = %+v, want every tier on z-ai/glm-5.4 in openrouter-glm-5-4", add)
	}
	if other := addRequest(t, "--preset", "openrouter", "--model", "qwen/qwen4-max"); other.Name == add.Name {
		t.Fatalf("two OpenRouter models share the pool %q", add.Name)
	}
}

func TestAccountAddModelDefaultsToThePresetsFirstAndAllowsAnyId(t *testing.T) {
	if add := addRequest(t, "--preset", "zai"); add.Models != agentcred.SingleModel("glm-5.4") || add.Name != "zai" {
		t.Fatalf("request = %+v, want the zai default on every tier", add)
	}
	if add := addRequest(t, "--preset", "zai", "--model", "glm-9"); add.Models != agentcred.SingleModel("glm-9") {
		t.Fatalf("request = %+v, want an id outside the list sent for the add-time check to judge", add)
	}
}

func TestAccountAddCustomNeedsABaseURLAndAModelAndAPoolName(t *testing.T) {
	add := addRequest(t, "--preset", "custom", "--upstream", "mine", "--base-url", "https://api.example.com/anthropic", "--model", "m1")
	if add.Name != "mine" || add.Models != agentcred.SingleModel("m1") || add.BaseURL != "https://api.example.com/anthropic" {
		t.Fatalf("request = %+v", add)
	}
}

func TestAccountAddRefusesAModelWithAModelMapOrWithoutAPool(t *testing.T) {
	for name, args := range map[string][]string{
		"model and map":        {"--preset", "zai", "--model", "glm-5.4", "--model-map", "default=x"},
		"model without a pool": {"--model", "glm-5.4"},
	} {
		t.Run(name, func(t *testing.T) {
			capture, err := runUpstreamAdd(t, "", append([]string{"--label", "k1", "--token-stdin"}, args...)...)
			if err == nil || capture.req != nil {
				t.Fatalf("err = %v, reached daemon = %v, want a refusal before the daemon", err, capture.req != nil)
			}
		})
	}
}

// Users never see a model map: the advanced flag still works for scripts but is
// not in the help.
func TestAccountAddHidesTheModelMapFlagFromHelp(t *testing.T) {
	add := findAddSubcommand(t)
	f := add.Flags().Lookup("model-map")
	if f == nil || !f.Hidden {
		t.Fatalf("model-map flag = %+v, want it present and hidden", f)
	}
	if strings.Contains(add.UsageString(), "model-map") || strings.Contains(add.UsageString(), "model map") {
		t.Fatalf("help mentions the model map:\n%s", add.UsageString())
	}
	if m := add.Flags().Lookup("model"); m == nil || !strings.Contains(m.Usage, "z-ai/glm-5.4") {
		t.Fatalf("--model help should list the curated models: %+v", m)
	}
}
