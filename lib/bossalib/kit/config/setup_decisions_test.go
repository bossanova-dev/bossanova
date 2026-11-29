package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSetupDecisions_MethodsAndSorting(t *testing.T) {
	var d SetupDecisions
	if !d.IsZero() {
		t.Fatal("zero SetupDecisions.IsZero() = false, want true")
	}
	if _, ok := d.Declined("gh-auth"); ok {
		t.Fatal("Declined on empty returned true")
	}
	if got := d.DeclinedMap(); got != nil {
		t.Fatalf("DeclinedMap on empty = %v, want nil", got)
	}
	if d.Clear("gh-auth") {
		t.Fatal("Clear on empty returned true")
	}

	if !d.Decline("tmux-on-daemon-path", "  headless server  ") {
		t.Fatal("first Decline = false, want true")
	}
	if d.Decline("tmux-on-daemon-path", "headless server") {
		t.Fatal("repeat Decline with same reason = true, want false")
	}
	if !d.Decline("gh-auth", "Uses SSH keys only") {
		t.Fatal("second Decline = false, want true")
	}

	want := []SetupDecision{
		{ID: "gh-auth", Reason: "Uses SSH keys only"},
		{ID: "tmux-on-daemon-path", Reason: "headless server"},
	}
	if !reflect.DeepEqual(d.DeclinedChecks, want) {
		t.Fatalf("DeclinedChecks = %+v, want %+v", d.DeclinedChecks, want)
	}

	reason, ok := d.Declined("gh-auth")
	if !ok || reason != "Uses SSH keys only" {
		t.Fatalf("Declined(gh-auth) = (%q, %v), want (Uses SSH keys only, true)", reason, ok)
	}

	if !d.Decline("gh-auth", "Replaced reason") {
		t.Fatal("Decline with updated reason = false, want true")
	}
	reason, ok = d.Declined("gh-auth")
	if !ok || reason != "Replaced reason" {
		t.Fatalf("Declined(gh-auth) after update = (%q, %v)", reason, ok)
	}

	gotMap := d.DeclinedMap()
	wantMap := map[string]string{
		"gh-auth":             "Replaced reason",
		"tmux-on-daemon-path": "headless server",
	}
	if !reflect.DeepEqual(gotMap, wantMap) {
		t.Fatalf("DeclinedMap() = %v, want %v", gotMap, wantMap)
	}

	if d.Clear("absent") {
		t.Fatal("Clear(absent) = true, want false")
	}
	if !d.Clear("gh-auth") {
		t.Fatal("Clear(gh-auth) = false, want true")
	}
	if !d.Clear("tmux-on-daemon-path") {
		t.Fatal("Clear(tmux-on-daemon-path) = false, want true")
	}
	if !d.IsZero() || d.DeclinedChecks != nil {
		t.Fatalf("after clearing all, SetupDecisions = %+v, want zero", d)
	}
}

func TestSettings_SetupDecisionsRoundTripAndOmitZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	s := DefaultSettings()
	s.SetupDecisions = SetupDecisions{DeclinedChecks: []SetupDecision{}}
	if err := SaveTo(path, s); err != nil {
		t.Fatalf("SaveTo(empty): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "setup_decisions") {
		t.Fatalf("empty setup_decisions was serialized:\n%s", data)
	}

	s.SetupDecisions.Decline("tmux-on-daemon-path", "No interactive sessions")
	s.SetupDecisions.Decline("gh-auth", "Offline host")
	if err := SaveTo(path, s); err != nil {
		t.Fatalf("SaveTo(populated): %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal saved settings: %v", err)
	}
	sdRaw, ok := raw["setup_decisions"].(map[string]any)
	if !ok {
		t.Fatalf("saved JSON missing setup_decisions object:\n%s", data)
	}
	declinedRaw, ok := sdRaw["declined"].([]any)
	if !ok || len(declinedRaw) != 2 {
		t.Fatalf("setup_decisions.declined = %#v, want 2 items", sdRaw["declined"])
	}
	first, _ := declinedRaw[0].(map[string]any)
	if first["id"] != "gh-auth" || first["reason"] != "Offline host" {
		t.Fatalf("first item = %#v, want gh-auth/Offline host", first)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if !reflect.DeepEqual(loaded.SetupDecisions, s.SetupDecisions) {
		t.Fatalf("loaded SetupDecisions = %+v, want %+v", loaded.SetupDecisions, s.SetupDecisions)
	}

	loaded.SetupDecisions.Clear("gh-auth")
	loaded.SetupDecisions.Clear("tmux-on-daemon-path")
	if err := SaveTo(path, loaded); err != nil {
		t.Fatalf("SaveTo(cleared): %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "setup_decisions") {
		t.Fatalf("cleared setup_decisions was still serialized:\n%s", data)
	}
}

func TestSetupDecisions_ReviewRecords(t *testing.T) {
	var d SetupDecisions
	if !d.IsZero() {
		t.Fatal("zero SetupDecisions.IsZero() = false, want true")
	}
	if _, ok := d.MachineReviewed(); ok {
		t.Fatal("MachineReviewed on zero returned true, want false")
	}
	if _, ok := d.RepoReviewed("repo-a"); ok {
		t.Fatal("RepoReviewed on zero returned true, want false")
	}

	jst := time.FixedZone("JST", 9*60*60)
	t1 := time.Date(2026, 11, 25, 13, 0, 0, 0, jst)
	d.MarkMachineReviewed([]string{"gh-auth", " ", "agent-runner", "gh-auth", ""}, t1)

	if d.IsZero() {
		t.Fatal("IsZero() = true after MarkMachineReviewed, want false")
	}
	gotMachine, ok := d.MachineReviewed()
	if !ok {
		t.Fatal("MachineReviewed() = false, want true")
	}
	wantMachine := SetupReview{
		ReviewedAt: time.Date(2026, 11, 25, 4, 0, 0, 0, time.UTC),
		CheckIDs:   []string{"agent-runner", "gh-auth"},
	}
	if !reflect.DeepEqual(gotMachine, wantMachine) {
		t.Fatalf("MachineReviewed() = %+v, want %+v", gotMachine, wantMachine)
	}
	if gotMachine.ReviewedAt.Location() != time.UTC {
		t.Fatalf("MachineReviewed().ReviewedAt location = %v, want UTC", gotMachine.ReviewedAt.Location())
	}

	gotMachine.CheckIDs[0] = "mutated"
	gotMachineAgain, _ := d.MachineReviewed()
	if gotMachineAgain.CheckIDs[0] != "agent-runner" {
		t.Fatalf("MachineReviewed() aliased internal CheckIDs slice: %v", gotMachineAgain.CheckIDs)
	}

	t2 := time.Date(2026, 11, 26, 5, 30, 0, 0, time.UTC)
	d.MarkMachineReviewed([]string{}, t2)
	gotMachine, ok = d.MachineReviewed()
	if !ok {
		t.Fatal("MachineReviewed() after empty mark = false, want true")
	}
	if gotMachine.CheckIDs == nil || len(gotMachine.CheckIDs) != 0 {
		t.Fatalf("empty MarkMachineReviewed CheckIDs = %#v, want non-nil empty slice", gotMachine.CheckIDs)
	}
	if !gotMachine.ReviewedAt.Equal(t2) {
		t.Fatalf("MachineReviewed().ReviewedAt = %v, want %v", gotMachine.ReviewedAt, t2)
	}

	d.MarkRepoReviewed("repo-b", []string{"zeta", "alpha", "zeta", "  "}, t1)
	d.MarkRepoReviewed("repo-a", []string{"repo-registered"}, t2)
	d.MarkRepoReviewed("", []string{"ignored"}, t2)

	if len(d.RepoReviews) != 2 {
		t.Fatalf("len(RepoReviews) = %d, want 2", len(d.RepoReviews))
	}
	if d.RepoReviews[0].RepoID != "repo-a" || d.RepoReviews[1].RepoID != "repo-b" {
		t.Fatalf("RepoReviews order = [%q, %q], want [repo-a, repo-b]", d.RepoReviews[0].RepoID, d.RepoReviews[1].RepoID)
	}
	gotRepoB, ok := d.RepoReviewed("repo-b")
	if !ok {
		t.Fatal("RepoReviewed(repo-b) = false, want true")
	}
	if !reflect.DeepEqual(gotRepoB, SetupReview{
		ReviewedAt: time.Date(2026, 11, 25, 4, 0, 0, 0, time.UTC),
		CheckIDs:   []string{"alpha", "zeta"},
	}) {
		t.Fatalf("RepoReviewed(repo-b) = %+v", gotRepoB)
	}
	gotRepoB.CheckIDs[0] = "mutated"
	gotRepoBAgain, _ := d.RepoReviewed("repo-b")
	if gotRepoBAgain.CheckIDs[0] != "alpha" {
		t.Fatalf("RepoReviewed() aliased internal CheckIDs slice: %v", gotRepoBAgain.CheckIDs)
	}
	if _, ok := d.RepoReviewed("repo-missing"); ok {
		t.Fatal("RepoReviewed(repo-missing) = true, want false")
	}

	t3 := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	d.MarkRepoReviewed("repo-b", []string{"only-one"}, t3)
	if len(d.RepoReviews) != 2 {
		t.Fatalf("len(RepoReviews) after replace = %d, want 2", len(d.RepoReviews))
	}
	gotRepoB, _ = d.RepoReviewed("repo-b")
	if !reflect.DeepEqual(gotRepoB, SetupReview{ReviewedAt: t3, CheckIDs: []string{"only-one"}}) {
		t.Fatalf("RepoReviewed(repo-b) after replace = %+v", gotRepoB)
	}
}

func TestSettings_SetupReviewsRoundTripAndOmitEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	s := DefaultSettings()
	s.SetupDecisions.Decline("gh-auth", "Offline host")
	if err := SaveTo(path, s); err != nil {
		t.Fatalf("SaveTo(declines only): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "machine_review") || strings.Contains(string(data), "repo_reviews") {
		t.Fatalf("absent reviews should be omitted:\n%s", data)
	}

	s2 := DefaultSettings()
	t1 := time.Date(2026, 11, 25, 4, 0, 0, 0, time.UTC)
	s2.SetupDecisions.MarkMachineReviewed([]string{"gh-auth", "agent-runner"}, t1)
	s2.SetupDecisions.MarkRepoReviewed("repo-2", []string{}, t1)
	s2.SetupDecisions.MarkRepoReviewed("repo-1", []string{"repo-registered"}, t1)
	if err := SaveTo(path, s2); err != nil {
		t.Fatalf("SaveTo(reviews): %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	sdRaw, ok := raw["setup_decisions"].(map[string]any)
	if !ok {
		t.Fatalf("missing setup_decisions in JSON:\n%s", data)
	}
	if _, hasDeclined := sdRaw["declined"]; hasDeclined {
		t.Fatalf("unexpected declined key when empty:\n%s", data)
	}
	repoReviewsRaw, ok := sdRaw["repo_reviews"].([]any)
	if !ok || len(repoReviewsRaw) != 2 {
		t.Fatalf("repo_reviews = %#v, want 2 items", sdRaw["repo_reviews"])
	}
	secondRepo, _ := repoReviewsRaw[1].(map[string]any)
	checkIDsRaw, ok := secondRepo["check_ids"].([]any)
	if !ok || len(checkIDsRaw) != 0 {
		t.Fatalf("empty check_ids serialized as %#v, want []", secondRepo["check_ids"])
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if !reflect.DeepEqual(loaded.SetupDecisions, s2.SetupDecisions) {
		t.Fatalf("round-trip SetupDecisions mismatch:\ngot:  %+v\nwant: %+v", loaded.SetupDecisions, s2.SetupDecisions)
	}
}
