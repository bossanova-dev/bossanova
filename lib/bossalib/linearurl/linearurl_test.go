package linearurl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testURL = "https://issues.so/graphql"

func repoWithConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, configFilename), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func apiURLConfig(raw string) string {
	return `{"trackerConfig":{"linear":{"apiUrl":` + raw + `}}}`
}

func TestRead(t *testing.T) {
	var (
		undeclared = Config{}
		invalid    = Config{Declared: true}
		valid      = Config{URL: testURL, Declared: true}
	)
	tests := []struct {
		name    string
		content string
		want    Config
	}{
		{"https URL", apiURLConfig(`"` + testURL + `"`), valid},
		{"surrounding space is trimmed", apiURLConfig(`"  ` + testURL + ` "`), valid},
		{"null", apiURLConfig("null"), invalid},
		{"number", apiURLConfig("7"), invalid},
		{"object", apiURLConfig("{}"), invalid},
		{"empty", apiURLConfig(`""`), invalid},
		{"http", apiURLConfig(`"http://issues.so/graphql"`), invalid},
		{"no scheme", apiURLConfig(`"issues.so/graphql"`), invalid},
		{"userinfo", apiURLConfig(`"https://user:secret@issues.so/graphql"`), invalid},
		{"username only", apiURLConfig(`"https://user@issues.so/graphql"`), invalid},
		{"no host", apiURLConfig(`"https:///graphql"`), invalid},
		{"port without host", apiURLConfig(`"https://:443/graphql"`), invalid},
		{"opaque", apiURLConfig(`"https:issues.so"`), invalid},
		{"unparseable", apiURLConfig(`"https://issues so/graphql"`), invalid},
		{"no apiUrl", `{"trackerConfig":{"linear":{"team":"Boss"}}}`, undeclared},
		{"no linear block", `{"trackerConfig":{}}`, undeclared},
		{"linear is null", `{"trackerConfig":{"linear":null}}`, undeclared},
		{"linear of the wrong type", `{"trackerConfig":{"linear":"x"}}`, undeclared},
		{"trackerConfig of the wrong type", `{"trackerConfig":[]}`, undeclared},
		{"document of the wrong type", `[]`, undeclared},
		{"bad JSON", `{"trackerConfig":{"linear":{"apiUrl":"` + testURL + `"}}`, undeclared},
		{"oversized", apiURLConfig(`"`+testURL+`"`) + strings.Repeat(" ", maxConfigBytes), undeclared},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Read(repoWithConfig(t, tt.content)); got != tt.want {
				t.Fatalf("Read = %+v, want %+v", got, tt.want)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		if got := Read(t.TempDir()); got != undeclared {
			t.Fatalf("Read = %+v, want undeclared", got)
		}
	})
	t.Run("missing directory", func(t *testing.T) {
		if got := Read(filepath.Join(t.TempDir(), "gone")); got != undeclared {
			t.Fatalf("Read = %+v, want undeclared", got)
		}
	})
	t.Run("empty dir never reads the working directory", func(t *testing.T) {
		t.Chdir(repoWithConfig(t, apiURLConfig(`"`+testURL+`"`)))
		for _, dir := range []string{"", "  "} {
			if got := Read(dir); got != undeclared {
				t.Fatalf("Read(%q) = %+v, want undeclared", dir, got)
			}
		}
	})
	t.Run("non-regular file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, configFilename), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := Read(dir); got != undeclared {
			t.Fatalf("Read of a directory = %+v, want undeclared", got)
		}
	})
	t.Run("symlinked file", func(t *testing.T) {
		target := repoWithConfig(t, apiURLConfig(`"`+testURL+`"`))
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(target, configFilename), filepath.Join(dir, configFilename)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if got := Read(dir); !got.Declared || got.URL != testURL {
			t.Fatalf("Read of a symlinked config = %+v, want the declared URL", got)
		}
	})
}

func TestConfigEndpointAppliesTrust(t *testing.T) {
	tests := []struct {
		name         string
		config       Config
		trusted      bool
		wantEndpoint string
		wantWithhold bool
	}{
		{"undeclared, trusted", Config{}, true, "", false},
		{"undeclared, untrusted", Config{}, false, "", false},
		{"valid, trusted", Config{URL: testURL, Declared: true}, true, testURL, false},
		{"valid, untrusted", Config{URL: testURL, Declared: true}, false, "", true},
		{"invalid, trusted", Config{Declared: true}, true, "", true},
		{"invalid, untrusted", Config{Declared: true}, false, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint, withhold := tt.config.Endpoint(tt.trusted)
			if endpoint != tt.wantEndpoint || withhold != tt.wantWithhold {
				t.Fatalf("Endpoint(%v) = (%q, %v), want (%q, %v)",
					tt.trusted, endpoint, withhold, tt.wantEndpoint, tt.wantWithhold)
			}
		})
	}
}
