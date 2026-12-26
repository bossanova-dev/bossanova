package projectconfig

import (
	"reflect"
	"strings"
	"testing"
)

const archiveHeader = `{"version":1,"project":"demo","repo":{"originUrl":"https://github.com/acme/demo"}`

func TestCheckDeletablePathRefusesWhatCouldMatchEverything(t *testing.T) {
	for _, pattern := range []string{
		"", "*", "**", "/", ".", "..", "./", "**/*", "*/**", "*/*", "?*", "*.*", ".*", "[a-z]*", "**/",
		"/build", "../other", "a//b", "a/./b", "!keep", `a\b`, "[", "tmp/[",
	} {
		if CheckDeletablePath(pattern) == nil {
			t.Errorf("CheckDeletablePath(%q) = nil, want an error", pattern)
		}
	}
	for _, pattern := range []string{
		".verify-evidence", ".verify-evidence/", "bin/plugins.sum", "**/*.gen-tmp",
		"infra/environments/tfplan*", "services/*/public/robots.txt", "**/.check-tfdata",
	} {
		if err := CheckDeletablePath(pattern); err != nil {
			t.Errorf("CheckDeletablePath(%q) = %v", pattern, err)
		}
	}
}

func TestMatchesDeletablePath(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		isDir, want   bool
	}{
		{".verify-evidence", ".verify-evidence/run/a.log", false, true},
		{".verify-evidence/", ".verify-evidence", true, true},
		{".verify-evidence/", ".verify-evidence", false, false},
		{".verify-evidence/", ".verify-evidence/a.log", false, true},
		{".verify-evidence", "web/.verify-evidence/a.log", false, false},
		{"**/.verify-evidence", "web/.verify-evidence/a.log", false, true},
		{"**/*.gen-tmp", "a.gen-tmp", false, true},
		{"**/*.gen-tmp", "a/b/c.gen-tmp", false, true},
		{"infra/environments/tfplan*", "infra/environments/tfplan.meta", false, true},
		{"infra/environments/tfplan*", "infra/environments/main.tf", false, false},
		{"bin/plugins.sum", "bin/deploy.sh", false, false},
		{"services/*/public/robots.txt", "services/web/public/robots.txt", false, true},
		{"services/*/public/robots.txt", "services/a/b/public/robots.txt", false, false},
	} {
		if got := MatchesDeletablePath([]string{tc.pattern}, tc.path, tc.isDir); got != tc.want {
			t.Errorf("MatchesDeletablePath(%q, %q, %v) = %v, want %v", tc.pattern, tc.path, tc.isDir, got, tc.want)
		}
	}
}

// Anything wrong with the file or with one pattern allows nothing at all.
func TestDeletablePathsInAllowsNothingFromABadFile(t *testing.T) {
	good := archiveHeader + `,"archive":{"deletablePaths":["bin/plugins.sum"]}}`
	if got := DeletablePathsIn([]byte(good)); !reflect.DeepEqual(got, []string{"bin/plugins.sum"}) {
		t.Fatalf("DeletablePathsIn = %v", got)
	}
	for name, file := range map[string]string{
		"one pattern that matches everything": archiveHeader + `,"archive":{"deletablePaths":["bin/plugins.sum","**"]}}`,
		"not JSON":                            good + "}",
		"a newer version":                     strings.Replace(good, `"version":1`, `"version":2`, 1),
		"a list that is not a list":           archiveHeader + `,"archive":{"deletablePaths":"bin"}}`,
		"no archive section":                  archiveHeader + `}`,
	} {
		if got := DeletablePathsIn([]byte(file)); got != nil {
			t.Errorf("%s: DeletablePathsIn = %v, want none", name, got)
		}
	}
}

func TestArchiveValidatesEncodesAndRoundTrips(t *testing.T) {
	cfg, warnings, err := Decode([]byte(archiveHeader + `,"archive":{"deletablePaths":["b","a/"]}}`))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Decode = %v, %v", warnings, err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	encoded, err := Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := Decode(encoded)
	if err != nil || !reflect.DeepEqual(again.Archive.DeletablePaths, []string{"a/", "b"}) {
		t.Fatalf("round trip = %+v, %v\n%s", again.Archive, err, encoded)
	}

	cfg.Archive.DeletablePaths = []string{"a", "*"}
	err = Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "archive.deletablePaths[1]") {
		t.Fatalf("Validate = %v, want the bad entry named", err)
	}
}
