package agentcred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func existingPool(t *testing.T) *UpstreamProfile {
	t.Helper()
	p, err := NewUpstreamProfile(UpstreamProfileInput{
		Name: "glm", BaseURL: "https://api.z.ai/api/anthropic", AuthScheme: AuthSchemeXAPIKey,
		APIKey: "sk-peer", Models: ModelMap{Default: "glm-5.4", Haiku: "glm-flash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUpstreamAddRoundTripsAndNeverShowsTheKey(t *testing.T) {
	add, err := NewUpstreamAdd(UpstreamAddInput{Name: "glm", APIKey: "sk-fake-key", NewPool: true})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := add.Blob()
	if err != nil {
		t.Fatal(err)
	}
	if !DeclaresUpstreamAdd(blob) || !DeclaresUpstreamProfile(blob) {
		t.Fatal("an add request must read as a third-party blob to every refusal guard")
	}
	if _, err := ParseUpstreamProfile(blob); err == nil {
		t.Fatal("an add request parsed as a stored profile")
	}
	back, err := ParseUpstreamAdd(blob)
	if err != nil {
		t.Fatal(err)
	}
	if back.Name != "glm" || !back.NewPool || back.APIKey.Reveal() != "sk-fake-key" {
		t.Fatalf("round trip = %+v", back)
	}
	if strings.Contains(add.APIKey.String(), "sk-fake-key") {
		t.Fatal("the key is not redacted")
	}
}

func TestUpstreamAddWithOnlyNameAndKeyJoinsAnExistingPool(t *testing.T) {
	add, err := NewUpstreamAdd(UpstreamAddInput{Name: "glm", APIKey: "sk-new"})
	if err != nil {
		t.Fatal(err)
	}
	pool := existingPool(t)
	got, err := add.ForExistingPool(pool)
	if err != nil {
		t.Fatal(err)
	}
	if got.BaseURL.String() != pool.BaseURL.String() || got.Scheme != AuthSchemeXAPIKey || got.Models != pool.Models || got.APIKey.Reveal() != "sk-new" {
		t.Fatalf("profile = %+v, want the pool's endpoint, scheme and map with the new key", got)
	}
}

func TestUpstreamAddKeepsWhatItStatesForThePoolCheck(t *testing.T) {
	add, err := NewUpstreamAdd(UpstreamAddInput{Name: "glm", APIKey: "sk-new", BaseURL: "https://elsewhere.example/anthropic", Models: ModelMap{Default: "other"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := add.ForExistingPool(existingPool(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.BaseURL.String() != "https://elsewhere.example/anthropic" || got.Models.Default != "other" {
		t.Fatalf("profile = %+v, want the stated endpoint and map kept so the pool check can compare them", got)
	}
}

func TestUpstreamAddForANewPoolNeedsAnEndpointAndModel(t *testing.T) {
	bare, _ := NewUpstreamAdd(UpstreamAddInput{Name: "fresh", APIKey: "sk-new"})
	if _, err := bare.ForNewPool(); err == nil {
		t.Fatal("a new pool with no endpoint or model was accepted")
	}
	full, _ := NewUpstreamAdd(UpstreamAddInput{Name: "fresh", APIKey: "sk-new", BaseURL: "https://api.example.com/anthropic", Models: ModelMap{Default: "m"}})
	got, err := full.ForNewPool()
	if err != nil {
		t.Fatal(err)
	}
	if got.Scheme != AuthSchemeBearer {
		t.Fatalf("scheme = %q, want bearer by default", got.Scheme)
	}
}

func TestNewUpstreamAddRefusesUnsafeInput(t *testing.T) {
	for name, in := range map[string]UpstreamAddInput{
		"plain http":          {Name: "glm", APIKey: "k", BaseURL: "http://api.z.ai"},
		"empty key":           {Name: "glm", APIKey: " "},
		"bad name":            {Name: "GLM pool", APIKey: "k"},
		"unknown scheme":      {Name: "glm", APIKey: "k", AuthScheme: "basic"},
		"map without default": {Name: "glm", APIKey: "k", Models: ModelMap{Opus: "o"}},
	} {
		if _, err := NewUpstreamAdd(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func presetBlob(t *testing.T, fields string) []byte {
	t.Helper()
	return []byte(`{"kind":"anthropic_compatible_add","api_key":"sk-fake-key",` + fields + `}`)
}

func TestParseUpstreamAddResolvesAPresetAndModelOnTheDaemon(t *testing.T) {
	add, err := ParseUpstreamAdd(presetBlob(t, `"preset":"zai","model":"glm-5.4"`))
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "zai" || add.BaseURL != "https://api.z.ai/api/anthropic" || add.AuthScheme != AuthSchemeBearer ||
		add.Models != SingleModel("glm-5.4") || !add.FromPreset || add.NewPool {
		t.Fatalf("add = %+v, want the zai preset on glm-5.4, from a preset", add)
	}
}

func TestParseUpstreamAddNamesAPoolAfterTheModelWhenAPresetHasSeveral(t *testing.T) {
	add, err := ParseUpstreamAdd(presetBlob(t, `"preset":"kimi","model":"kimi-k3.1-pro"`))
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "kimi-k3-1-pro" || add.Models.Default != "kimi-k3.1-pro" {
		t.Fatalf("add = %+v, want the pool named for the model", add)
	}
	other, err := ParseUpstreamAdd(presetBlob(t, `"preset":"openrouter","model":"vendor/some-new-model"`))
	if err != nil {
		t.Fatal(err)
	}
	if other.Name != "openrouter-some-new-model" {
		t.Fatalf("name = %q, want a model outside the list to get its own pool", other.Name)
	}
}

func TestParseUpstreamAddCustomNeedsOnlyABaseURLAndAModel(t *testing.T) {
	add, err := ParseUpstreamAdd(presetBlob(t, `"preset":"custom","base_url":"https://api.example.com/anthropic","model":"m-1"`))
	if err != nil {
		t.Fatal(err)
	}
	if add.Name != "custom-example" || add.BaseURL != "https://api.example.com/anthropic" || add.Models != SingleModel("m-1") {
		t.Fatalf("add = %+v", add)
	}
	if _, err := ParseUpstreamAdd(presetBlob(t, `"preset":"custom","model":"m-1"`)); err == nil {
		t.Fatal("custom with no base URL was accepted")
	}
}

func TestParseUpstreamAddRefusesAnUnknownPresetAndAModelWithoutOne(t *testing.T) {
	if _, err := ParseUpstreamAdd(presetBlob(t, `"preset":"nope","model":"m"`)); err == nil || !strings.Contains(err.Error(), "unknown preset") {
		t.Fatalf("err = %v, want an unknown preset refusal", err)
	}
	if _, err := ParseUpstreamAdd(presetBlob(t, `"model":"m"`)); err == nil {
		t.Fatal("a model with no preset was accepted")
	}
	if _, err := ParseUpstreamAdd(presetBlob(t, `"preset":"zai","model":"glm-5.4","models":{"default":"x"}`)); err == nil {
		t.Fatal("a model and a model map together were accepted")
	}
}

func TestCustomPoolName(t *testing.T) {
	for base, want := range map[string]string{
		"https://api.example.com/anthropic": "custom-example",
		"https://llm.corp.example.co:8443/": "custom-example",
		"https://gateway.internal":          "custom-gateway",
		"https://10.0.0.5/v1":               "custom",
	} {
		got, err := CustomPoolName(base)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if got != want {
			t.Fatalf("%s: name = %q, want %q", base, got, want)
		}
	}
	long, err := CustomPoolName("https://api.a-very-long-vendor-name-that-keeps-going.com")
	if err != nil || len(long) > 32 || !upstreamNameRE.MatchString(long) {
		t.Fatalf("long host: name = %q, err = %v, want a valid name of at most 32 characters", long, err)
	}
	if _, err := CustomPoolName("http://api.example.com"); err == nil {
		t.Fatal("a plain http endpoint was accepted")
	}
}

// vendorAddFixture is the request format the web builds, shared with the web's
// own test so neither side can change it alone.
type vendorAddFixture struct {
	Cases []struct {
		Name    string          `json:"name"`
		Request json.RawMessage `json:"request"`
		Parsed  struct {
			Name       string `json:"name"`
			FromPreset bool   `json:"fromPreset"`
		} `json:"parsed"`
	} `json:"cases"`
}

func TestParseUpstreamAddAcceptsTheRequestsTheWebBuilds(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "vendor-add-requests.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture vendorAddFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the shared fixture has no cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			add, err := ParseUpstreamAdd(c.Request)
			if err != nil {
				t.Fatalf("the daemon refused what the web builds: %v", err)
			}
			if add.Name != c.Parsed.Name || add.FromPreset != c.Parsed.FromPreset {
				t.Fatalf("add = {name %q, fromPreset %v}, want {%q, %v}", add.Name, add.FromPreset, c.Parsed.Name, c.Parsed.FromPreset)
			}
		})
	}
}
