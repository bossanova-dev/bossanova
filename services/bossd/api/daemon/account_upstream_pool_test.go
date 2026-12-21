package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

func addBlob(t *testing.T, in agentcred.UpstreamAddInput) []byte {
	t.Helper()
	add, err := agentcred.NewUpstreamAdd(in)
	if err != nil {
		t.Fatalf("NewUpstreamAdd: %v", err)
	}
	blob, err := add.Blob()
	if err != nil {
		t.Fatalf("Blob: %v", err)
	}
	return blob
}

func poolServer(t *testing.T) (*Server, *fakeCredStore, *fakePinger) {
	t.Helper()
	creds := newFakeCredStore()
	srv, _ := newAccountServer(t, creds, nil)
	pinger := &fakePinger{}
	srv.accountSmoke = pinger
	return srv, creds, pinger
}

func storedProfile(t *testing.T, creds *fakeCredStore, id string) *agentcred.UpstreamProfile {
	t.Helper()
	p, err := agentcred.ParseUpstreamProfile(creds.blobs[id])
	if err != nil {
		t.Fatalf("stored credential is not a profile: %v", err)
	}
	return p
}

func TestAddUpstreamKeyToExistingPoolNeedsOnlyTheNameAndKey(t *testing.T) {
	srv, creds, pinger := poolServer(t)
	models := agentcred.ModelMap{Default: "glm-5.4", Haiku: "glm-flash"}
	first, err := addClaude(srv, "glm-1", profileBlobWithModels(t, "glm", "https://api.z.ai/api/anthropic", "sk-fake-one", models))
	if err != nil {
		t.Fatal(err)
	}

	second, err := addClaude(srv, "glm-2", addBlob(t, agentcred.UpstreamAddInput{Name: "glm", APIKey: "sk-fake-two"}))
	if err != nil {
		t.Fatalf("add by pool name: %v", err)
	}

	got := storedProfile(t, creds, second.GetId())
	want := storedProfile(t, creds, first.GetId())
	if got.BaseURL.String() != want.BaseURL.String() || got.Scheme != want.Scheme || got.Models != want.Models {
		t.Fatalf("second key stored %+v, want the pool's endpoint, scheme and map %+v", got, want)
	}
	if got.APIKey.Reveal() != "sk-fake-two" {
		t.Fatal("the second key was not stored")
	}
	if second.GetUpstreamName() != "glm" || pinger.calls != 2 {
		t.Fatalf("pool = %q, pings = %d, want glm and every key pinged", second.GetUpstreamName(), pinger.calls)
	}
}

func TestAddUpstreamKeyStillMeetsThePoolEqualityCheckWhenItStatesTheProfile(t *testing.T) {
	srv, _, _ := poolServer(t)
	if _, err := addClaude(srv, "glm-1", profileBlob(t, "glm", "https://api.z.ai/api/anthropic", "sk-fake-one")); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]agentcred.UpstreamAddInput{
		"endpoint":    {Name: "glm", APIKey: "sk-fake-two", BaseURL: "https://proxy.example.com/anthropic"},
		"model map":   {Name: "glm", APIKey: "sk-fake-two", Models: agentcred.ModelMap{Default: "other-model"}},
		"auth scheme": {Name: "glm", APIKey: "sk-fake-two", AuthScheme: agentcred.AuthSchemeXAPIKey},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := addClaude(srv, "glm-2", addBlob(t, in))
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("err = %v, want FailedPrecondition", err)
			}
		})
	}
	// The same values as the pool's are accepted.
	if _, err := addClaude(srv, "glm-2", addBlob(t, agentcred.UpstreamAddInput{
		Name: "glm", APIKey: "sk-fake-two", BaseURL: "https://api.z.ai/api/anthropic", AuthScheme: agentcred.AuthSchemeBearer,
		Models: agentcred.ModelMap{Default: "deepseek-chat"},
	})); err != nil {
		t.Fatalf("add that restates the pool's profile: %v", err)
	}
}

func TestAddUpstreamKeyRefusesATypoedPoolNameAndListsThePools(t *testing.T) {
	srv, creds, pinger := poolServer(t)
	for i, name := range []string{"glm", "glm", "kimi"} {
		if _, err := addClaude(srv, "k"+string(rune('a'+i)), profileBlob(t, name, "https://"+name+".example.com/anthropic", "sk-fake-"+string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	stored, pings := len(creds.blobs), pinger.calls

	_, err := addClaude(srv, "typo", addBlob(t, agentcred.UpstreamAddInput{Name: "gml", APIKey: "sk-fake-typo", BaseURL: "https://gml.example.com/anthropic", Models: agentcred.ModelMap{Default: "m"}}))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	for _, want := range []string{"glm (2 keys)", "kimi (1 key)", "gml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", err, want)
		}
	}
	if len(creds.blobs) != stored || pinger.calls != pings {
		t.Fatal("a refused typo reached the vendor or the keyring")
	}
	accounts, _ := srv.accounts.ListByProvider(context.Background(), domain.AgentAccountProviderClaude)
	if len(accounts) != 3 {
		t.Fatalf("%d accounts after the refusal, want 3", len(accounts))
	}
}

func TestAddUpstreamKeyCreatesANewPoolOnlyWhenAskedOnceOthersExist(t *testing.T) {
	srv, creds, _ := poolServer(t)
	// With no pool at all, the first one needs no flag.
	first, err := addClaude(srv, "glm-1", addBlob(t, agentcred.UpstreamAddInput{Name: "glm", APIKey: "sk-fake-one", BaseURL: "https://api.z.ai/api/anthropic", Models: agentcred.ModelMap{Default: "glm-5.4"}}))
	if err != nil {
		t.Fatalf("first pool: %v", err)
	}
	if storedProfile(t, creds, first.GetId()).Scheme != agentcred.AuthSchemeBearer {
		t.Fatal("scheme did not default to bearer")
	}

	kimi := agentcred.UpstreamAddInput{Name: "kimi", APIKey: "sk-fake-two", BaseURL: "https://api.moonshot.ai/anthropic", Models: agentcred.ModelMap{Default: "kimi-k3"}}
	if _, err := addClaude(srv, "kimi-1", addBlob(t, kimi)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second pool without new-pool: err = %v, want FailedPrecondition", err)
	}
	kimi.NewPool = true
	created, err := addClaude(srv, "kimi-1", addBlob(t, kimi))
	if err != nil {
		t.Fatalf("explicit new pool: %v", err)
	}
	if created.GetUpstreamName() != "kimi" {
		t.Fatalf("pool = %q, want kimi", created.GetUpstreamName())
	}
}

func TestAddUpstreamNewPoolFlagRefusesAnExistingPoolAndABareNewPool(t *testing.T) {
	srv, _, _ := poolServer(t)
	if _, err := addClaude(srv, "glm-1", profileBlob(t, "glm", "https://api.z.ai/api/anthropic", "sk-fake-one")); err != nil {
		t.Fatal(err)
	}
	if _, err := addClaude(srv, "glm-2", addBlob(t, agentcred.UpstreamAddInput{Name: "glm", APIKey: "sk-fake-two", NewPool: true})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("new-pool on an existing pool: err = %v, want FailedPrecondition", err)
	}
	if _, err := addClaude(srv, "fresh-1", addBlob(t, agentcred.UpstreamAddInput{Name: "fresh", APIKey: "sk-fake-three", NewPool: true})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("new pool with no endpoint: err = %v, want InvalidArgument", err)
	}
	// A preset with no model ids, such as openrouter, leaves the map to the caller.
	_, err := addClaude(srv, "or-1", addBlob(t, agentcred.UpstreamAddInput{Name: "openrouter", APIKey: "sk-fake-four", NewPool: true, BaseURL: "https://openrouter.ai/api"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "give a model") {
		t.Fatalf("new pool with an endpoint and no model: err = %v, want InvalidArgument naming the model", err)
	}
}

func TestRefreshRefusesAnAddRequest(t *testing.T) {
	srv, _, _ := poolServer(t)
	acct, err := addClaude(srv, "glm-1", profileBlob(t, "glm", "https://api.z.ai/api/anthropic", "sk-fake-one"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.RefreshAgentAccount(context.Background(), connect.NewRequest(&pb.RefreshAgentAccountRequest{Id: acct.GetId(), Credential: addBlob(t, agentcred.UpstreamAddInput{Name: "glm", APIKey: "sk-fake-two"})}))
	if err == nil {
		t.Fatal("refresh accepted an add request as a credential")
	}
}

func presetAddBlob(fields string) []byte {
	return presetAddBlobWithKey("sk-fake-web", fields)
}

func presetAddBlobWithKey(key, fields string) []byte {
	return []byte(`{"kind":"anthropic_compatible_add","api_key":"` + key + `",` + fields + `}`)
}

// The web sends a preset and one model; the daemon fills the endpoint and the
// model map from its own table, so the web carries no copy of it. Naming a
// preset is the explicit choice to start that provider's pool, even beside
// other pools, and a second key for the same preset joins it.
func TestAddUpstreamKeyFromAPresetStartsOrJoinsItsPool_Accounts_AC301544(t *testing.T) {
	srv, creds, pinger := poolServer(t)
	if _, err := addClaude(srv, "other", profileBlob(t, "kimi", "https://kimi.example.com/anthropic", "sk-fake-other")); err != nil {
		t.Fatal(err)
	}

	first, err := addClaude(srv, "zai-1", presetAddBlob(`"preset":"zai","model":"glm-5.4"`))
	if err != nil {
		t.Fatalf("first key of a preset beside another pool: %v", err)
	}
	got := storedProfile(t, creds, first.GetId())
	if first.GetUpstreamName() != "zai" || got.BaseURL.String() != "https://api.z.ai/api/anthropic" || got.Models != agentcred.SingleModel("glm-5.4") || got.APIKey.Reveal() != "sk-fake-web" {
		t.Fatalf("stored %+v in pool %q, want the zai preset on glm-5.4 with the key", got, first.GetUpstreamName())
	}

	second, err := addClaude(srv, "zai-2", presetAddBlobWithKey("sk-fake-web-two", `"preset":"zai","model":"glm-5.4"`))
	if err != nil {
		t.Fatalf("second key of the preset: %v", err)
	}
	if second.GetUpstreamName() != "zai" || pinger.calls != 3 {
		t.Fatalf("pool = %q, pings = %d, want the second key in zai and every key pinged", second.GetUpstreamName(), pinger.calls)
	}
}

// A preset add is still held to the pool's own endpoint and model: a model other
// than the pool's is a different pool, never a quiet change to this one.
func TestAddUpstreamKeyFromAPresetKeepsThePoolCheck_Accounts_AC301544(t *testing.T) {
	srv, creds, _ := poolServer(t)
	if _, err := addClaude(srv, "z1", presetAddBlob(`"preset":"zai","model":"glm-5.4"`)); err != nil {
		t.Fatal(err)
	}
	stored := len(creds.blobs)
	// An explicit pool name with another model for the same preset is refused.
	_, err := addClaude(srv, "z2", presetAddBlob(`"preset":"zai","name":"zai","model":"glm-other"`))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if len(creds.blobs) != stored {
		t.Fatal("a refused preset add reached the keyring")
	}
}

// An unknown preset or a custom endpoint without a base URL is refused with a
// message that names the problem and never the key.
func TestAddUpstreamKeyFromAPresetRefusesBadInput_Accounts_AC301544(t *testing.T) {
	srv, _, pinger := poolServer(t)
	for name, fields := range map[string]string{
		"unknown preset":    `"preset":"nope","model":"m"`,
		"custom no url":     `"preset":"custom","model":"m"`,
		"model with no one": `"model":"m"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := addClaude(srv, "bad", presetAddBlob(fields))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want InvalidArgument", err)
			}
			if strings.Contains(err.Error(), "sk-fake-web") {
				t.Fatalf("refusal %q repeats the key", err)
			}
		})
	}
	if pinger.calls != 0 {
		t.Fatal("a refused request reached the vendor")
	}
}
