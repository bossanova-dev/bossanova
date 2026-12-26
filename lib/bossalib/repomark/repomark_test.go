package repomark

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The web and Mac suites read the same file.
type vectors struct {
	Colors []string `json:"colors"`
	Icons  []string `json:"icons"`
	Cases  []struct {
		OriginURL   string `json:"originUrl"`
		DisplayName string `json:"displayName"`
		Key         string `json:"key"`
		Color       string `json:"color"`
		Icon        string `json:"icon"`
	} `json:"cases"`
	OverrideRepository struct {
		OriginURL   string `json:"originUrl"`
		DisplayName string `json:"displayName"`
	} `json:"overrideRepository"`
	Overrides []struct {
		Color       string `json:"color"`
		Icon        string `json:"icon"`
		ExpectColor string `json:"expectColor"`
		ExpectIcon  string `json:"expectIcon"`
	} `json:"overrides"`
}

func load(t *testing.T) vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) == 0 || len(v.Overrides) == 0 {
		t.Fatal("vectors are empty")
	}
	return v
}

func TestSharedVectors(t *testing.T) {
	v := load(t)
	if !slices.Equal(Colors(), v.Colors) || !slices.Equal(Icons(), v.Icons) {
		t.Fatalf("palette %v and icons %v differ from the shared vectors", Colors(), Icons())
	}
	for _, c := range v.Cases {
		if key := Key(c.OriginURL, c.DisplayName); key != c.Key {
			t.Errorf("Key(%q, %q) = %q, want %q", c.OriginURL, c.DisplayName, key, c.Key)
		}
		if got, want := Default(c.OriginURL, c.DisplayName), (Mark{Color: c.Color, Icon: c.Icon}); got != want {
			t.Errorf("Default(%q, %q) = %v, want %v", c.OriginURL, c.DisplayName, got, want)
		}
	}
	repo := v.OverrideRepository
	for _, o := range v.Overrides {
		got := Resolve(repo.OriginURL, repo.DisplayName, o.Color, o.Icon)
		if want := (Mark{Color: o.ExpectColor, Icon: o.ExpectIcon}); got != want {
			t.Errorf("Resolve(%q, %q) = %v, want %v", o.Color, o.Icon, got, want)
		}
	}
}

func TestIsStorable(t *testing.T) {
	for name, want := range map[string]bool{
		"": true, "teal": true, "a-newer-name": true,
		"#ff0000": false, "ff0000": false, "Teal": false, "two words": false, "-teal": false,
	} {
		if got := IsStorable(name); got != want {
			t.Errorf("IsStorable(%q) = %v, want %v", name, got, want)
		}
	}
}
