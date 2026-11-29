package repos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type fakeCommittedConfigApplier struct {
	preview    CommittedConfigPreview
	previewErr error
	applyOut   string
	applyErr   error

	previewCalls int
	previewRepo  *pb.Repo
	applyCalls   int
	applyRepo    *pb.Repo
	applyShown   CommittedConfigPreview
	applyConfirm bool
}

func (f *fakeCommittedConfigApplier) PreviewCommitted(_ context.Context, repo *pb.Repo) (CommittedConfigPreview, error) {
	f.previewCalls++
	f.previewRepo = repo
	return f.preview, f.previewErr
}

func (f *fakeCommittedConfigApplier) ApplyCommitted(_ context.Context, repo *pb.Repo, shown CommittedConfigPreview, confirmed bool) (string, error) {
	f.applyCalls++
	f.applyRepo = repo
	f.applyShown = shown
	f.applyConfirm = confirmed
	return f.applyOut, f.applyErr
}

func updateRepoAdd(t *testing.T, m RepoAddModel, msg tea.Msg) (RepoAddModel, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	rm, ok := updated.(RepoAddModel)
	if !ok {
		t.Fatalf("Update returned %T, want RepoAddModel", updated)
	}
	return rm, cmd
}

func runNonSpinnerMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, runNonSpinnerMsgs(sub)...)
		}
		return out
	}
	switch msg.(type) {
	case committedConfigPreviewMsg, committedConfigAppliedMsg:
		return []tea.Msg{msg}
	default:
		return nil
	}
}

func drainProjectConfigCmd(t *testing.T, m RepoAddModel, cmd tea.Cmd) (RepoAddModel, tea.Cmd) {
	t.Helper()
	msgs := runNonSpinnerMsgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 committed-config msg from cmd, got %d (%#v)", len(msgs), msgs)
	}
	return updateRepoAdd(t, m, msgs[0])
}

func TestRepoAddCommittedConfigNilApplier_ProjectConfig_AC270701(t *testing.T) {
	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}

	for _, tc := range []struct {
		name string
		msg  tea.Msg
	}{
		{name: "registered", msg: RepoRegisteredMsg{Repo: repo}},
		{name: "cloned", msg: RepoClonedMsg{Repo: repo}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
			m.SetGitHubActions(fakeGitHubActions{})
			m.phase = repoAddPhaseDetails

			rm, cmd := updateRepoAdd(t, m, tc.msg)
			if cmd != nil {
				t.Fatalf("nil applier returned unexpected cmd")
			}
			if !rm.Done() {
				t.Fatal("nil applier should complete immediately")
			}
			if rm.phase == repoAddPhaseProjectConfig {
				t.Fatal("nil applier should not enter project config phase")
			}
		})
	}
}

func TestRepoAddCommittedConfigNotFoundAndNoWrites_ProjectConfig_AC270701(t *testing.T) {
	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}

	for _, tc := range []struct {
		name    string
		msg     tea.Msg
		preview CommittedConfigPreview
	}{
		{
			name:    "not found on register",
			msg:     RepoRegisteredMsg{Repo: repo},
			preview: CommittedConfigPreview{Found: false},
		},
		{
			name:    "no writes on clone",
			msg:     RepoClonedMsg{Repo: repo},
			preview: CommittedConfigPreview{Found: true, HasWrites: false, Source: "origin/main:.boss-project.json"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			applier := &fakeCommittedConfigApplier{preview: tc.preview}
			m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
			m.SetGitHubActions(fakeGitHubActions{})
			m.SetCommittedConfigApplier(applier)
			m.phase = repoAddPhaseDetails

			rm, cmd := updateRepoAdd(t, m, tc.msg)
			if rm.Done() {
				t.Fatal("should wait for async preview before completing")
			}
			v := rm.View()
			if !strings.Contains(stripANSI(v.Content), "Reading .boss-project.json…") {
				t.Fatalf("expected reading spinner line, got:\n%s", v.Content)
			}
			if v.MouseMode != tea.MouseModeNone {
				t.Fatalf("MouseMode = %v while reading, want MouseModeNone", v.MouseMode)
			}

			rm, nextCmd := drainProjectConfigCmd(t, rm, cmd)
			if nextCmd != nil {
				t.Fatal("expected no follow-up cmd when there are no writes")
			}
			if applier.previewCalls != 1 || applier.previewRepo != repo {
				t.Fatalf("preview calls = %d repo = %v, want 1 and %v", applier.previewCalls, applier.previewRepo, repo)
			}
			if applier.applyCalls != 0 {
				t.Fatalf("apply calls = %d, want 0", applier.applyCalls)
			}
			if !rm.Done() {
				t.Fatal("expected Done() after preview found no writes")
			}
		})
	}
}

func TestRepoAddCommittedConfigSafeWritesAutoApply_ProjectConfig_AC270701(t *testing.T) {
	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}
	preview := CommittedConfigPreview{
		Found:             true,
		HasWrites:         true,
		NeedsConfirmation: false,
		Source:            "origin/main:.boss-project.json",
		Text:              "adopt cron factory-verify: enabled=false\n",
	}
	applier := &fakeCommittedConfigApplier{preview: preview, applyOut: "applied"}

	m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
	m.SetGitHubActions(fakeGitHubActions{})
	m.SetCommittedConfigApplier(applier)
	m.phase = repoAddPhaseDetails

	rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{Repo: repo})
	rm, applyCmd := drainProjectConfigCmd(t, rm, cmd)

	if rm.phase == repoAddPhaseProjectConfig {
		t.Fatal("safe writes must not stop at confirmation phase")
	}
	if rm.Done() {
		t.Fatal("should wait for async apply before completing")
	}
	if v := rm.View(); v.MouseMode != tea.MouseModeNone {
		t.Fatalf("MouseMode = %v while applying, want MouseModeNone", v.MouseMode)
	}

	rm, nextCmd := drainProjectConfigCmd(t, rm, applyCmd)
	if nextCmd != nil {
		t.Fatal("expected no follow-up cmd after safe apply")
	}
	if applier.applyCalls != 1 {
		t.Fatalf("apply calls = %d, want 1", applier.applyCalls)
	}
	if applier.applyConfirm {
		t.Fatal("safe writes must call ApplyCommitted with confirmed=false")
	}
	if applier.applyShown != preview {
		t.Fatalf("apply shown = %+v, want %+v", applier.applyShown, preview)
	}
	if !rm.Done() {
		t.Fatal("expected Done() after safe apply completes")
	}
}

func TestRepoAddCommittedConfigConfirmation_ProjectConfig_AC270702(t *testing.T) {
	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}
	preview := CommittedConfigPreview{
		Found:             true,
		HasWrites:         true,
		NeedsConfirmation: true,
		Source:            "origin/main:.boss-project.json",
		Text:              "adopt cron factory-verify: enabled=false\nupdate repo: is_trusted=true (needs confirmation)\n",
	}

	for _, tc := range []struct {
		name        string
		key         tea.KeyPressMsg
		wantConfirm bool
	}{
		{name: "enter applies all", key: tea.KeyPressMsg{Code: tea.KeyEnter}, wantConfirm: true},
		{name: "esc skips marked changes", key: tea.KeyPressMsg{Code: tea.KeyEscape}, wantConfirm: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			applier := &fakeCommittedConfigApplier{preview: preview, applyOut: "applied"}
			m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
			m.SetGitHubActions(fakeGitHubActions{})
			m.SetCommittedConfigApplier(applier)
			m.phase = repoAddPhaseDetails
			m.SetSize(100, 30)

			rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{Repo: repo})
			rm, nextCmd := drainProjectConfigCmd(t, rm, cmd)
			if nextCmd != nil {
				t.Fatal("confirmation screen should wait for user key")
			}
			if rm.phase != repoAddPhaseProjectConfig {
				t.Fatalf("phase = %d, want repoAddPhaseProjectConfig (%d)", rm.phase, repoAddPhaseProjectConfig)
			}
			if applier.applyCalls != 0 {
				t.Fatalf("apply called before user confirmed: %d", applier.applyCalls)
			}
			if rm.TextEntryActive() {
				t.Fatal("TextEntryActive() should be false on confirmation screen")
			}

			v := rm.View()
			if v.MouseMode != tea.MouseModeNone {
				t.Fatalf("MouseMode = %v on confirmation screen, want MouseModeNone", v.MouseMode)
			}
			plain := stripANSI(v.Content)
			for _, want := range []string{
				"origin/main:.boss-project.json",
				"is_trusted=true (needs confirmation)",
				"[enter] apply all",
				"[esc] skip marked changes",
			} {
				if !strings.Contains(plain, want) {
					t.Errorf("confirmation view missing %q; got:\n%s", want, plain)
				}
			}

			rm, applyCmd := updateRepoAdd(t, rm, tc.key)
			if rm.Done() {
				t.Fatal("should wait for async apply after key press")
			}
			rm, doneCmd := drainProjectConfigCmd(t, rm, applyCmd)
			if doneCmd != nil {
				t.Fatal("expected nil cmd after apply completes")
			}
			if applier.applyCalls != 1 {
				t.Fatalf("apply calls = %d, want 1", applier.applyCalls)
			}
			if applier.applyConfirm != tc.wantConfirm {
				t.Fatalf("confirmed = %v, want %v", applier.applyConfirm, tc.wantConfirm)
			}
			if applier.applyShown != preview {
				t.Fatalf("shown = %+v, want %+v", applier.applyShown, preview)
			}
			if !rm.Done() {
				t.Fatal("expected Done() after apply completes")
			}
		})
	}
}

func TestRepoAddCommittedConfigErrorsNonFatal_ProjectConfig_AC270702(t *testing.T) {
	t.Run("preview error shows notice and esc continues to GitHub App prompt", func(t *testing.T) {
		repo := &pb.Repo{
			Id:                "repo-1",
			DisplayName:       "demo",
			LocalPath:         "/tmp/demo",
			OriginUrl:         "https://github.com/org/demo.git",
			DefaultBaseBranch: "main",
		}
		applier := &fakeCommittedConfigApplier{previewErr: errors.New("invalid JSON at line 3")}
		m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetGitHubAppInstall(signedInRepoAddAuth(), &fakeGitHubAppClient{})
		m.SetCommittedConfigApplier(applier)
		m.phase = repoAddPhaseDetails

		rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{Repo: repo})
		rm, nextCmd := drainProjectConfigCmd(t, rm, cmd)
		if nextCmd != nil {
			t.Fatal("error notice should wait for esc")
		}
		if rm.Done() {
			t.Fatal("preview error must not auto-complete")
		}

		v := rm.View()
		if v.MouseMode != tea.MouseModeNone {
			t.Fatalf("MouseMode = %v on error notice, want MouseModeNone", v.MouseMode)
		}
		plain := stripANSI(v.Content)
		for _, want := range []string{
			`Repository "demo" was added, but applying .boss-project.json failed:`,
			"invalid JSON at line 3",
			"Run `boss project apply` in the checkout.",
			"[esc] continue",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("preview error view missing %q; got:\n%s", want, plain)
			}
		}

		rm, escCmd := updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyEscape})
		if escCmd != nil {
			t.Fatal("esc on error notice should transition synchronously to GitHub App prompt")
		}
		if rm.Done() {
			t.Fatal("should offer GitHub App prompt before marking done")
		}
		if rm.phase != repoAddPhaseGitHubAppPrompt {
			t.Fatalf("phase = %d, want repoAddPhaseGitHubAppPrompt (%d)", rm.phase, repoAddPhaseGitHubAppPrompt)
		}
	})

	t.Run("apply error shows notice and esc continues to done", func(t *testing.T) {
		repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}
		applier := &fakeCommittedConfigApplier{
			preview: CommittedConfigPreview{
				Found:     true,
				HasWrites: true,
				Source:    "origin/main:.boss-project.json",
				Text:      "adopt cron factory-verify: enabled=false\n",
			},
			applyErr: errors.New("plan changed since it was shown"),
		}
		m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetCommittedConfigApplier(applier)
		m.phase = repoAddPhaseDetails

		rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{Repo: repo})
		rm, applyCmd := drainProjectConfigCmd(t, rm, cmd)
		rm, nextCmd := drainProjectConfigCmd(t, rm, applyCmd)
		if nextCmd != nil {
			t.Fatal("apply error notice should wait for esc")
		}
		if rm.Done() {
			t.Fatal("apply error must not auto-complete")
		}

		plain := stripANSI(rm.View().Content)
		if !strings.Contains(plain, `Repository "demo" was added, but applying .boss-project.json failed:`) ||
			!strings.Contains(plain, "plan changed since it was shown") ||
			!strings.Contains(plain, "Run `boss project apply` in the checkout.") {
			t.Fatalf("unexpected apply error view:\n%s", plain)
		}

		rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyEscape})
		if !rm.Done() {
			t.Fatal("esc on apply error notice should finish add")
		}
	})
}

func TestRepoAddCommittedConfigHeldConfigErr_ProjectConfig_AC270701(t *testing.T) {
	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}
	applier := &fakeCommittedConfigApplier{
		preview: CommittedConfigPreview{
			Found:     true,
			HasWrites: true,
			Source:    "origin/main:.boss-project.json",
			Text:      "adopt cron factory-verify: enabled=false\n",
		},
		applyOut: "applied",
	}

	m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
	m.SetGitHubActions(fakeGitHubActions{})
	m.SetCommittedConfigApplier(applier)
	m.phase = repoAddPhaseDetails

	rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{
		Repo:      repo,
		ConfigErr: errors.New("settings write failed"),
	})
	rm, applyCmd := drainProjectConfigCmd(t, rm, cmd)
	rm, nextCmd := drainProjectConfigCmd(t, rm, applyCmd)
	if nextCmd != nil {
		t.Fatal("expected nil cmd when surfacing held configErr")
	}
	if rm.Done() {
		t.Fatal("held configErr must show notice instead of auto-completing")
	}
	plain := stripANSI(rm.View().Content)
	if !strings.Contains(plain, "saving its options failed") || !strings.Contains(plain, "settings write failed") {
		t.Fatalf("expected held configErr notice after committed config step; got:\n%s", plain)
	}

	rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !rm.Done() {
		t.Fatal("esc on held configErr notice should complete add")
	}
}

func TestRepoAddCommittedConfigScrollableConfirmation(t *testing.T) {
	var planLines []string
	for i := 1; i <= 30; i++ {
		planLines = append(planLines, fmt.Sprintf(`create cron "job-%02d" on "workstation" (needs confirmation): schedule "*/15 * * * *"`, i))
	}
	planLines = append(planLines, `update repo "repo.isTrusted" on "workstation" (needs confirmation); isTrusted: "false" -> "true"`)

	repo := &pb.Repo{Id: "repo-1", DisplayName: "demo", LocalPath: "/tmp/demo", DefaultBaseBranch: "main"}
	preview := CommittedConfigPreview{
		Found:             true,
		HasWrites:         true,
		NeedsConfirmation: true,
		Source:            "origin/main:.boss-project.json",
		Text:              strings.Join(planLines, "\n") + "\n",
	}
	applier := &fakeCommittedConfigApplier{preview: preview, applyOut: "applied"}

	const termWidth, termHeight = 80, 24
	m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
	m.SetGitHubActions(fakeGitHubActions{})
	m.SetCommittedConfigApplier(applier)
	m.phase = repoAddPhaseDetails
	m.SetSize(termWidth, termHeight)

	rm, cmd := updateRepoAdd(t, m, RepoRegisteredMsg{Repo: repo})
	rm, _ = drainProjectConfigCmd(t, rm, cmd)

	assertFits := func(stage string, content string) string {
		t.Helper()
		plain := stripANSI(content)
		rendered := strings.Split(plain, "\n")
		if got := ui.BannerOverhead + len(rendered); got > termHeight {
			t.Fatalf("%s: rendered %d lines (+%d banner = %d > %d):\n%s", stage, len(rendered), ui.BannerOverhead, got, termHeight, plain)
		}
		for _, want := range []string{"[enter] apply all", "[↑/↓] scroll", "[esc] skip marked changes"} {
			if !strings.Contains(plain, want) {
				t.Errorf("%s: missing %q in:\n%s", stage, want, plain)
			}
		}
		return plain
	}

	top := assertFits("initial", rm.View().Content)
	if !strings.Contains(top, `"job-01"`) {
		t.Fatalf("initial view missing top entry:\n%s", top)
	}
	if strings.Contains(top, `"repo.isTrusted"`) {
		t.Fatalf("initial view unexpectedly contains bottom entry before scrolling:\n%s", top)
	}

	// Scroll down by one line, then page down, then jump to end.
	rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyDown})
	rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyPgDown})
	rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyEnd})
	bottom := assertFits("bottom", rm.View().Content)
	if !strings.Contains(bottom, `"repo.isTrusted"`) {
		t.Fatalf("end view missing bottom confirmation entry:\n%s", bottom)
	}
	if strings.Contains(bottom, `"job-01"`) {
		t.Fatalf("end view still shows top entry:\n%s", bottom)
	}

	// Jump back to top with home.
	rm, _ = updateRepoAdd(t, rm, tea.KeyPressMsg{Code: tea.KeyHome})
	backTop := assertFits("home", rm.View().Content)
	if !strings.Contains(backTop, `"job-01"`) {
		t.Fatalf("home view did not return to top:\n%s", backTop)
	}
}
