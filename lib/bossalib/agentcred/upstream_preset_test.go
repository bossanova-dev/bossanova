package agentcred

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryPresetBuildsAValidAddOnItsDefaultModel(t *testing.T) {
	for _, p := range UpstreamPresets() {
		if p.Name == PresetCustom {
			continue
		}
		add, err := BuildUpstreamAdd(p.Name, "", UpstreamAddInput{APIKey: "sk-fake"})
		if err != nil {
			t.Fatalf("preset %s: %v", p.Name, err)
		}
		profile, err := add.ForNewPool()
		if err != nil {
			t.Fatalf("preset %s: %v", p.Name, err)
		}
		if profile.Models != SingleModel(p.DefaultModel()) || profile.BaseURL.String() != p.BaseURL || profile.Scheme != AuthSchemeBearer {
			t.Fatalf("preset %s built %+v, want every tier on %s at %s", p.Name, profile, p.DefaultModel(), p.BaseURL)
		}
		if add.Name != p.PoolName(p.DefaultModel()) {
			t.Fatalf("preset %s pool = %q, want %q", p.Name, add.Name, p.PoolName(p.DefaultModel()))
		}
	}
}

func TestPresetModelChoicesAreTheCuratedLists(t *testing.T) {
	want := map[string][]string{
		"zai":        {"glm-5.4"},
		"kimi":       {"kimi-k3", "kimi-k3.1-pro"},
		"deepseek":   {"deepseek-flash", "deepseek-v4-pro"},
		"openrouter": {"z-ai/glm-5.4", "moonshotai/kimi-k3.1-pro", "deepseek/deepseek-v4.1-flash", "minimax/minimax-m4", "qwen/qwen4-max"},
		"custom":     nil,
	}
	for _, p := range UpstreamPresets() {
		if !slices.Equal(p.ModelChoices, want[p.Name]) {
			t.Errorf("preset %s models = %v, want %v", p.Name, p.ModelChoices, want[p.Name])
		}
	}
}

func TestPresetListIsACopy(t *testing.T) {
	UpstreamPresets()[1].ModelChoices[0] = "tampered"
	p, _ := LookupUpstreamPreset("zai")
	if p.DefaultModel() != "glm-5.4" {
		t.Fatalf("a caller edited the preset table through its copy: %q", p.DefaultModel())
	}
}

func TestModelRoutesEveryTierAndNamesThePoolPerModel(t *testing.T) {
	add, err := BuildUpstreamAdd("openrouter", "minimax/minimax-m4", UpstreamAddInput{APIKey: "sk-fake"})
	if err != nil {
		t.Fatal(err)
	}
	if add.Models != SingleModel("minimax/minimax-m4") || add.Name != "openrouter-minimax-m4" {
		t.Fatalf("add = %+v, want every tier on minimax and a pool named for it", add)
	}
	other, _ := BuildUpstreamAdd("openrouter", "", UpstreamAddInput{APIKey: "sk-fake"})
	if other.Name == add.Name {
		t.Fatalf("two OpenRouter models share the pool %q", add.Name)
	}
}

func TestPoolNameIsAValidNameForEveryCuratedModel(t *testing.T) {
	seen := map[string]string{}
	for _, p := range UpstreamPresets() {
		for _, m := range append(slices.Clone(p.ModelChoices), "Odd/Model_ID:Beta 1.0!") {
			name := p.PoolName(m)
			if !upstreamNameRE.MatchString(name) {
				t.Errorf("preset %s model %q: pool name %q is not valid", p.Name, m, name)
			}
			if prev, dup := seen[name]; dup && prev != m && slices.Contains(p.ModelChoices, m) {
				t.Errorf("models %q and %q share the pool %q", prev, m, name)
			}
			seen[name] = m
		}
	}
	z, _ := LookupUpstreamPreset("zai")
	if z.PoolName("glm-5.4") != "zai" || z.PoolName("anything-else") != "zai" {
		t.Fatal("a one-model preset names its pool after itself")
	}
	or, _ := LookupUpstreamPreset("openrouter")
	if got := or.PoolName("z-ai/glm-5.4"); got != "openrouter-glm-5-4" {
		t.Fatalf("pool name = %q, want openrouter-glm-5-4", got)
	}
	if got := or.PoolName("some/" + strings.Repeat("x", 60)); len(got) > 32 {
		t.Fatalf("pool name %q is longer than 32", got)
	}
}

func TestAnIdOutsideTheCuratedListIsAllowed(t *testing.T) {
	add, err := BuildUpstreamAdd("zai", "glm-9", UpstreamAddInput{APIKey: "sk-fake"})
	if err != nil || add.Models != SingleModel("glm-9") {
		t.Fatalf("add = %+v, err = %v, want glm-9 accepted for the ping to judge", add, err)
	}
}

func TestPresetYieldsToExplicitValues(t *testing.T) {
	add, err := BuildUpstreamAdd("zai", "", UpstreamAddInput{Name: "zai-work", AuthScheme: AuthSchemeXAPIKey, APIKey: "sk-fake", Models: ModelMap{Opus: "glm-big"}})
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "zai-work" || add.AuthScheme != AuthSchemeXAPIKey || add.Models.Opus != "glm-big" || add.Models.Default != "glm-5.4" {
		t.Fatalf("add = %+v, want the stated name, scheme and opus over the preset", add)
	}
}

func TestCustomNeedsAPoolNameAnEndpointAndAModel(t *testing.T) {
	if _, err := BuildUpstreamAdd("custom", "m", UpstreamAddInput{APIKey: "k", BaseURL: "https://api.example.com/anthropic"}); err == nil {
		t.Fatal("custom with no pool name was accepted")
	}
	add, err := BuildUpstreamAdd("custom", "m", UpstreamAddInput{Name: "mine", APIKey: "k", BaseURL: "https://api.example.com/anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := add.ForNewPool(); err != nil || p.Models != SingleModel("m") {
		t.Fatalf("profile = %+v, err = %v", p, err)
	}
	bare, _ := BuildUpstreamAdd("custom", "", UpstreamAddInput{Name: "mine", APIKey: "k"})
	if _, err := bare.ForNewPool(); err == nil {
		t.Fatal("custom with no endpoint or model built a pool")
	}
}

func TestModelAndModelMapAreExclusiveAndAnUnknownPresetIsRefused(t *testing.T) {
	if _, err := BuildUpstreamAdd("zai", "glm-5.4", UpstreamAddInput{APIKey: "k", Models: ModelMap{Default: "x"}}); err == nil {
		t.Fatal("a model and a model map were both accepted")
	}
	if _, err := BuildUpstreamAdd("nonesuch", "", UpstreamAddInput{Name: "p", APIKey: "k"}); err == nil {
		t.Fatal("unknown preset accepted")
	}
	if _, ok := LookupUpstreamPreset("nonesuch"); ok {
		t.Fatal("found a preset that does not exist")
	}
}

// A pool registered by hand with the same endpoint and ids is joined by the
// preset, because the pool check compares resolved maps.
func TestZaiPresetMatchesTheHandRegisteredPool(t *testing.T) {
	p, _ := LookupUpstreamPreset("zai")
	hand := ModelMap{Default: "glm-5.4", Opus: "glm-5.4", Sonnet: "glm-5.4", Haiku: "glm-5.4"}
	if p.BaseURL != "https://api.z.ai/api/anthropic" || p.Scheme != AuthSchemeBearer || p.Models.Resolved() != hand.Resolved() {
		t.Fatalf("zai preset = %+v, want the hand-registered pool's profile", p)
	}
}
