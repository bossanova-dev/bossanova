package projectconfig

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSetupRoundTripAndSorting_BossInit_AC272404(t *testing.T) {
	raw := []byte(`{
  "version": 1,
  "project": "example",
  "repo": {
    "originUrl": "https://github.com/acme/example"
  },
  "setup": {
    "declined": [
      {
        "id": "repo-registered",
        "reason": "Managed outside bossd."
      },
      {
        "id": "dependabot",
        "reason": "We use Renovate."
      }
    ]
  }
}
`)
	cfg, warnings := mustDecode(t, raw)
	if len(warnings) != 0 {
		t.Fatalf("unexpected decode warnings: %v", warnings)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if cfg.Setup == nil || len(cfg.Setup.Declined) != 2 {
		t.Fatalf("decoded Setup = %+v", cfg.Setup)
	}
	if cfg.Setup.Declined[0].ID != "repo-registered" {
		t.Fatalf("unexpected decoded order: %+v", cfg.Setup.Declined)
	}

	encoded := mustEncode(t, cfg)
	if cfg.Setup.Declined[0].ID != "repo-registered" {
		t.Fatal("Encode mutated cfg.Setup.Declined")
	}

	again, againWarnings := mustDecode(t, encoded)
	if len(againWarnings) != 0 {
		t.Fatalf("re-decode warnings: %v", againWarnings)
	}
	if got := []string{again.Setup.Declined[0].ID, again.Setup.Declined[1].ID}; !reflect.DeepEqual(got, []string{"dependabot", "repo-registered"}) {
		t.Fatalf("sorted ids = %v, want [dependabot repo-registered]", got)
	}
	reencoded := mustEncode(t, again)
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("round-trip not byte-stable:\nfirst:\n%s\nsecond:\n%s", encoded, reencoded)
	}
}

func TestSetupValidate_BossInit_AC272404(t *testing.T) {
	cases := []struct {
		name     string
		declined []SetupDecision
		wantErr  string
	}{
		{
			name: "valid kebab-case ids",
			declined: []SetupDecision{
				{ID: "dependabot", Reason: "We use Renovate."},
				{ID: "node-on-daemon-path", Reason: "CI only"},
				{ID: "ci2", Reason: "Custom runner"},
			},
		},
		{
			name: "duplicate id",
			declined: []SetupDecision{
				{ID: "dependabot", Reason: "first"},
				{ID: "dependabot", Reason: "second"},
			},
			wantErr: "setup.declined[1].id: duplicate",
		},
		{
			name:     "empty id",
			declined: []SetupDecision{{ID: "", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "uppercase id",
			declined: []SetupDecision{{ID: "DependaBot", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "underscore id",
			declined: []SetupDecision{{ID: "gh_auth", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "leading hyphen id",
			declined: []SetupDecision{{ID: "-dependabot", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "trailing hyphen id",
			declined: []SetupDecision{{ID: "dependabot-", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "double hyphen id",
			declined: []SetupDecision{{ID: "gh--auth", Reason: "why"}},
			wantErr:  "setup.declined[0].id:",
		},
		{
			name:     "empty reason",
			declined: []SetupDecision{{ID: "dependabot", Reason: ""}},
			wantErr:  "setup.declined[0].reason: required",
		},
		{
			name:     "whitespace reason",
			declined: []SetupDecision{{ID: "dependabot", Reason: "   \t\n "}},
			wantErr:  "setup.declined[0].reason: required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{
				Version: SchemaVersion,
				Project: "example",
				Repo:    Repo{OriginURL: "https://github.com/acme/example"},
				Setup:   &Setup{Declined: tc.declined},
			}
			err := Validate(cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestSetupHelpers(t *testing.T) {
	var nilSetup *Setup
	if got := nilSetup.DeclinedMap(); got != nil {
		t.Fatalf("nil Setup.DeclinedMap() = %v, want nil", got)
	}
	if !nilSetup.IsEmpty() {
		t.Fatal("nil Setup.IsEmpty() = false, want true")
	}
	if nilSetup.ClearDeclined("dependabot") {
		t.Fatal("nil Setup.ClearDeclined() = true, want false")
	}

	s := &Setup{}
	if !s.SetDeclined("repo-registered", "  local only  ") {
		t.Fatal("first SetDeclined() = false, want true")
	}
	if s.SetDeclined("repo-registered", "local only") {
		t.Fatal("idempotent SetDeclined() = true, want false")
	}
	if !s.SetDeclined("dependabot", "We use Renovate.") {
		t.Fatal("second SetDeclined() = false, want true")
	}
	if got := []string{s.Declined[0].ID, s.Declined[1].ID}; !reflect.DeepEqual(got, []string{"dependabot", "repo-registered"}) {
		t.Fatalf("Declined order = %v, want sorted", got)
	}
	if !s.SetDeclined("dependabot", "Updated reason") {
		t.Fatal("updating reason SetDeclined() = false, want true")
	}
	wantMap := map[string]string{
		"dependabot":      "Updated reason",
		"repo-registered": "local only",
	}
	if got := s.DeclinedMap(); !reflect.DeepEqual(got, wantMap) {
		t.Fatalf("DeclinedMap() = %v, want %v", got, wantMap)
	}

	if s.ClearDeclined("absent") {
		t.Fatal("ClearDeclined(absent) = true, want false")
	}
	if !s.ClearDeclined("dependabot") {
		t.Fatal("ClearDeclined(dependabot) = false, want true")
	}
	if !s.ClearDeclined("repo-registered") {
		t.Fatal("ClearDeclined(repo-registered) = false, want true")
	}
	if !s.IsEmpty() || s.Declined != nil {
		t.Fatalf("after clearing all, Setup = %+v, want empty with nil slice", s)
	}
}

func TestReadSetup(t *testing.T) {
	dir := t.TempDir()

	got, err := ReadSetup(dir)
	if err != nil || got != nil {
		t.Fatalf("ReadSetup(missing) = (%+v, %v), want (nil, nil)", got, err)
	}

	cfg, err := NewMinimalForSetup("git@github.com:acme/example.git", nil)
	if err != nil {
		t.Fatalf("NewMinimalForSetup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), mustEncode(t, cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = ReadSetup(dir)
	if err != nil || got != nil {
		t.Fatalf("ReadSetup(no setup) = (%+v, %v), want (nil, nil)", got, err)
	}

	want := &Setup{Declined: []SetupDecision{{ID: "dependabot", Reason: "Renovate"}}}
	cfg, err = NewMinimalForSetup("git@github.com:acme/example.git", want)
	if err != nil {
		t.Fatalf("NewMinimalForSetup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), mustEncode(t, cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = ReadSetup(dir)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadSetup(present) = (%+v, %v), want (%+v, nil)", got, err, want)
	}

	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSetup(dir); err == nil {
		t.Fatal("ReadSetup(malformed) = nil, want error")
	}

	externalDir := t.TempDir()
	externalPath := filepath.Join(externalDir, FileName)
	externalCfg, err := NewMinimalForSetup("git@github.com:acme/external.git", want)
	if err != nil {
		t.Fatalf("NewMinimalForSetup: %v", err)
	}
	if err := os.WriteFile(externalPath, mustEncode(t, externalCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkDir := t.TempDir()
	if err := os.Symlink(externalPath, filepath.Join(symlinkDir, FileName)); err != nil {
		t.Fatal(err)
	}
	got, err = ReadSetup(symlinkDir)
	if err == nil || !strings.Contains(err.Error(), "symlink") || got != nil {
		t.Fatalf("ReadSetup(symlink) = (%+v, %v), want (nil, symlink error)", got, err)
	}
}

func TestNewMinimalForSetupMatchesExportSlug(t *testing.T) {
	origins := []string{
		"git@github.com:acme/My_Repo.Name.git",
		"https://github.com/acme/example.git",
		"https://github.com/acme/---.git",
	}
	for _, origin := range origins {
		in := baseExportInput()
		in.Repo.OriginUrl = origin
		exported, _, err := Export(in)
		if err != nil {
			t.Fatalf("Export(%q): %v", origin, err)
		}

		setup := &Setup{Declined: []SetupDecision{{ID: "dependabot", Reason: "Renovate"}}}
		minimal, err := NewMinimalForSetup(origin, setup)
		if err != nil {
			t.Fatalf("NewMinimalForSetup(%q): %v", origin, err)
		}
		if minimal.Project != exported.Project {
			t.Fatalf("origin %q: minimal slug = %q, export slug = %q", origin, minimal.Project, exported.Project)
		}
		if minimal.Repo.OriginURL != exported.Repo.OriginURL {
			t.Fatalf("origin %q: minimal origin = %q, export origin = %q", origin, minimal.Repo.OriginURL, exported.Repo.OriginURL)
		}
		if minimal.Daemons != nil || minimal.Crons != nil || minimal.Cloud != nil {
			t.Fatalf("minimal config must leave other sections absent: %+v", minimal)
		}
		setup.Declined[0].Reason = "mutated"
		if minimal.Setup.Declined[0].Reason != "Renovate" {
			t.Fatal("NewMinimalForSetup aliased input Setup slice")
		}
	}

	if _, err := NewMinimalForSetup("not-a-url", nil); err == nil {
		t.Fatal("NewMinimalForSetup(invalid origin) = nil, want error")
	}
}

func TestExportKeepsSetup_BossInit_AC272404(t *testing.T) {
	in := baseExportInput()
	in.Setup = &Setup{
		Declined: []SetupDecision{
			{ID: "repo-registered", Reason: "Local only"},
			{ID: "dependabot", Reason: "We use Renovate."},
		},
	}
	cfg, _, encoded := mustExport(t, in)
	if cfg.Setup == nil || len(cfg.Setup.Declined) != 2 {
		t.Fatalf("exported Setup = %+v", cfg.Setup)
	}
	in.Setup.Declined[0].Reason = "changed"
	if cfg.Setup.Declined[0].Reason != "Local only" {
		t.Fatal("Export aliased ExportInput.Setup slice")
	}
	back, warnings := mustDecode(t, encoded)
	if len(warnings) != 0 || Validate(back) != nil {
		t.Fatalf("exported config with setup invalid: warnings=%v err=%v", warnings, Validate(back))
	}
	if got := []string{back.Setup.Declined[0].ID, back.Setup.Declined[1].ID}; !reflect.DeepEqual(got, []string{"dependabot", "repo-registered"}) {
		t.Fatalf("encoded setup ids = %v, want sorted", got)
	}

	bad := baseExportInput()
	bad.Setup = &Setup{Declined: []SetupDecision{{ID: "Bad_ID", Reason: ""}}}
	if _, _, err := Export(bad); err == nil {
		t.Fatal("Export accepted invalid Setup")
	}
}

func TestSchemaDescribesSetup_BossInit_AC272404(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(Schema(), &schema); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema missing top-level properties")
	}
	setupProp, ok := props["setup"].(map[string]any)
	if !ok || setupProp["$ref"] != "#/$defs/setup" {
		t.Fatalf("schema properties.setup = %#v, want $ref #/$defs/setup", setupProp)
	}
	defs, ok := schema["$defs"].(map[string]any)
	if !ok {
		t.Fatal("schema missing $defs")
	}
	setupDef, ok := defs["setup"].(map[string]any)
	if !ok {
		t.Fatal("schema missing $defs.setup")
	}
	setupProps, ok := setupDef["properties"].(map[string]any)
	if !ok || setupProps["declined"] == nil {
		t.Fatalf("schema $defs.setup.properties = %#v, want declined", setupProps)
	}
	decisionDef, ok := defs["setupDecision"].(map[string]any)
	if !ok {
		t.Fatal("schema missing $defs.setupDecision")
	}
	decisionProps, ok := decisionDef["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema $defs.setupDecision missing properties")
	}
	idProp, _ := decisionProps["id"].(map[string]any)
	if idProp["pattern"] != setupCheckID.String() {
		t.Fatalf("setupDecision.id pattern = %v, want %q", idProp["pattern"], setupCheckID.String())
	}
	reasonProp, _ := decisionProps["reason"].(map[string]any)
	if reasonProp["minLength"] != float64(1) {
		t.Fatalf("setupDecision.reason minLength = %v, want 1", reasonProp["minLength"])
	}
}
