package repos

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type fakeRepoAddLinearLabels struct {
	target      bool
	targetFn    func(*pb.Repo) bool
	targetCalls int
	checkGap    LinearLabelGap
	checkErr    error
	checkCalls  int
	checkCtx    context.Context
	checkRepo   *pb.Repo
	createRes   LinearLabelResult
	createCalls int
	createCtx   context.Context
	createdGaps []LinearLabelGap
}

func (f *fakeRepoAddLinearLabels) LinearLabelTarget(repo *pb.Repo) bool {
	f.targetCalls++
	if f.targetFn != nil {
		return f.targetFn(repo)
	}
	return f.target
}

func (f *fakeRepoAddLinearLabels) CheckLinearLabels(ctx context.Context, repo *pb.Repo) (LinearLabelGap, error) {
	f.checkCalls++
	f.checkCtx = ctx
	f.checkRepo = repo
	return f.checkGap, f.checkErr
}

func (f *fakeRepoAddLinearLabels) CreateLinearLabels(ctx context.Context, _ *pb.Repo, gap LinearLabelGap) LinearLabelResult {
	f.createCalls++
	f.createCtx = ctx
	f.createdGaps = append(f.createdGaps, gap)
	return f.createRes
}

type fakeRepoAddLinearError struct {
	class  string
	detail string
}

func (e fakeRepoAddLinearError) Error() string { return e.detail }
func (e fakeRepoAddLinearError) Class() string { return e.class }

func collectNonSpinnerMsgs(cmd tea.Cmd) []tea.Msg {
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
			out = append(out, collectNonSpinnerMsgs(sub)...)
		}
		return out
	}
	if _, ok := msg.(spinner.TickMsg); ok {
		return nil
	}
	return []tea.Msg{msg}
}

func updateRepoAddWithCmd(t *testing.T, m RepoAddModel, msg tea.Msg) (RepoAddModel, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	rm, ok := updated.(RepoAddModel)
	if !ok {
		t.Fatalf("Update returned %T, want RepoAddModel", updated)
	}
	return rm, cmd
}

func driveRepoAddMsgs(t *testing.T, m RepoAddModel, msgs []tea.Msg) RepoAddModel {
	t.Helper()
	for _, msg := range msgs {
		m, _ = updateRepoAddWithCmd(t, m, msg)
	}
	return m
}

func newRepoAddForLinearLabels(linear LinearLabelClient, withGitHubApp bool) RepoAddModel {
	m := NewRepoAddModel(&repoAddStubClient{}, context.Background())
	m.SetGitHubActions(fakeGitHubActions{})
	if linear != nil {
		m.SetLinearLabels(linear)
	}
	if withGitHubApp {
		gh := &fakeGitHubAppClient{installURL: "https://github.com/apps/bossanova-dev/installations/new"}
		m.SetGitHubAppInstall(signedInRepoAddAuth(), gh)
	}
	return m
}

func TestRepoAddLinearLabels_ConfirmAndCreate_RepoSettings_AC274401(t *testing.T) {
	gap := LinearLabelGap{
		Workspace: "Acme Corp",
		Team:      "Engineering (ENG)",
		TeamID:    "team-eng-1",
		Missing:   []string{"agent-build", "epic"},
	}

	t.Run("confirm names workspace team and missing labels then creates once and finishes", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target:   true,
			checkGap: gap,
			createRes: LinearLabelResult{
				Created: []string{"agent-build", "epic"},
			},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})

		if m.Done() {
			t.Fatal("expected label check phase before Done()")
		}
		if fake.targetCalls != 1 {
			t.Fatalf("targetCalls = %d, want 1", fake.targetCalls)
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Checking Linear pipeline labels…") {
			t.Fatalf("expected checking view; got:\n%s", view)
		}

		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))
		if fake.checkCalls != 1 {
			t.Fatalf("checkCalls = %d, want 1", fake.checkCalls)
		}
		if m.Done() {
			t.Fatal("expected confirm screen before Done()")
		}
		if m.TextEntryActive() {
			t.Fatal("TextEntryActive() = true on confirm screen; want false so ctrl+x aliases to esc")
		}
		confirmView := m.View()
		if confirmView.MouseMode != tea.MouseModeNone {
			t.Fatalf("MouseMode = %v, want MouseModeNone on confirm screen", confirmView.MouseMode)
		}
		plainConfirm := stripANSI(confirmView.Content)
		for _, want := range []string{
			`Create the missing Linear labels agent-build, epic in workspace "Acme Corp", team Engineering (ENG)?`,
			"shared",
			"boss init --merge --create-labels",
			"[enter] create  [esc] skip",
		} {
			if !strings.Contains(plainConfirm, want) {
				t.Fatalf("confirm screen missing %q; view:\n%s", want, plainConfirm)
			}
		}

		m, createCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m, extraCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if extraCmd != nil {
			t.Fatal("second Enter while creating returned unexpected cmd")
		}
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(createCmd))

		if fake.createCalls != 1 {
			t.Fatalf("createCalls = %d, want 1", fake.createCalls)
		}
		if !slices.Equal(fake.createdGaps[0].Missing, gap.Missing) || fake.createdGaps[0].TeamID != gap.TeamID {
			t.Fatalf("created gap = %+v, want %+v", fake.createdGaps[0], gap)
		}
		plainResult := stripANSI(m.View().Content)
		for _, want := range []string{"created agent-build", "created epic"} {
			if !strings.Contains(plainResult, want) {
				t.Fatalf("result screen missing %q; view:\n%s", want, plainResult)
			}
		}
		if strings.Contains(plainResult, "boss init --merge --create-labels") {
			t.Fatalf("result screen should not show fix command when nothing failed; view:\n%s", plainResult)
		}
		if m.Done() {
			t.Fatal("expected user acknowledgement on result screen before Done()")
		}

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if !m.Done() {
			t.Fatalf("expected Done()=true after continuing from result; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("continues to GitHub App prompt after creating labels when applicable", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target:   true,
			checkGap: gap,
			createRes: LinearLabelResult{
				Created: []string{"agent-build", "epic"},
			},
		}
		m := newRepoAddForLinearLabels(fake, true)
		m, cmd := updateRepoAddWithCmd(t, m, RepoClonedMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "@acme/widgets", OriginUrl: "https://github.com/acme/widgets.git"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		m, createCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(createCmd))

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if m.Done() {
			t.Fatal("expected GitHub App prompt before Done()")
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt after label phase; got:\n%s", view)
		}
	})
}

func TestRepoAddLinearLabels_SkipWithEscAndCtrlX_RepoSettings_AC274402(t *testing.T) {
	gap := LinearLabelGap{
		Workspace: "Acme Corp",
		Team:      "Engineering (ENG)",
		TeamID:    "team-eng-1",
		Missing:   []string{"agent-build", "needs-human"},
	}

	t.Run("esc on confirm creates nothing and finishes", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true, checkGap: gap}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0 after esc", fake.createCalls)
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true after esc skip; view:\n%s", stripANSI(m.View().Content))
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Repository registered!") || strings.Contains(view, "Create the missing Linear labels") {
			t.Fatalf("expected registered view after esc skip; got:\n%s", view)
		}

		m, afterSkipCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if afterSkipCmd != nil {
			t.Fatal("enter after esc skip returned unexpected cmd")
		}
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0 after enter following esc skip", fake.createCalls)
		}

		m, secondCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		if secondCmd != nil || !m.Done() {
			t.Fatalf("expected Done()=true and nil cmd when phase already ran once; cmd=%v done=%v", secondCmd != nil, m.Done())
		}
		if fake.checkCalls != 1 || fake.createCalls != 0 {
			t.Fatalf("calls after repeat = (check=%d, create=%d), want (1, 0)", fake.checkCalls, fake.createCalls)
		}
	})

	t.Run("ctrl+x on confirm without GitHub App finishes and ignores enter", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true, checkGap: gap}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
		if !m.Done() {
			t.Fatalf("expected Done()=true after ctrl+x skip; view:\n%s", stripANSI(m.View().Content))
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Repository registered!") || strings.Contains(view, "Create the missing Linear labels") {
			t.Fatalf("expected registered view after ctrl+x skip; got:\n%s", view)
		}

		m, afterSkipCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if afterSkipCmd != nil {
			t.Fatal("enter after ctrl+x skip returned unexpected cmd")
		}
		if !m.Done() {
			t.Fatal("expected Done()=true after enter following ctrl+x skip")
		}
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0 after enter following ctrl+x skip", fake.createCalls)
		}
	})

	t.Run("ctrl+x on confirm creates nothing and continues to GitHub App prompt", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true, checkGap: gap}
		m := newRepoAddForLinearLabels(fake, true)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "@acme/widgets", OriginUrl: "https://github.com/acme/widgets.git"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		if m.TextEntryActive() {
			t.Fatal("TextEntryActive() = true on confirm screen; want false")
		}
		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0 after ctrl+x", fake.createCalls)
		}
		if m.Done() {
			t.Fatal("expected GitHub App prompt before Done()")
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt after ctrl+x skip; got:\n%s", view)
		}
	})

	t.Run("late check result arriving after skip is dropped", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true, checkGap: gap}
		m := newRepoAddForLinearLabels(fake, true)
		m, checkCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "@acme/widgets", OriginUrl: "https://github.com/acme/widgets.git"},
		})

		lateMsgs := collectNonSpinnerMsgs(checkCmd)
		if len(lateMsgs) == 0 {
			t.Fatal("expected in-flight check message")
		}

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt immediately after skipping check; got:\n%s", view)
		}

		m = driveRepoAddMsgs(t, m, lateMsgs)
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0", fake.createCalls)
		}
		view := stripANSI(m.View().Content)
		if strings.Contains(view, "Create the missing Linear labels") {
			t.Fatalf("late check result re-opened confirm screen:\n%s", view)
		}
		if !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt to remain active; got:\n%s", view)
		}
	})
}

func TestRepoAddLinearLabels_SkipWhenNotApplicableOrNoneMissing_RepoSettings_AC274403(t *testing.T) {
	t.Run("no missing labels checks once and finishes with no label confirm", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target:   true,
			checkGap: LinearLabelGap{Workspace: "Acme Corp", Team: "Engineering (ENG)", TeamID: "team-1"},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		if fake.checkCalls != 1 {
			t.Fatalf("checkCalls = %d, want 1", fake.checkCalls)
		}
		if fake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0", fake.createCalls)
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true when no labels are missing; view:\n%s", stripANSI(m.View().Content))
		}
		if view := stripANSI(m.View().Content); strings.Contains(view, "Create the missing Linear labels") {
			t.Fatalf("unexpected label confirm screen:\n%s", view)
		}
	})

	t.Run("no missing labels continues to GitHub App prompt when applicable", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target:   true,
			checkGap: LinearLabelGap{Workspace: "Acme Corp", Team: "Engineering (ENG)", TeamID: "team-1"},
		}
		m := newRepoAddForLinearLabels(fake, true)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "@acme/widgets", OriginUrl: "https://github.com/acme/widgets.git"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		if fake.checkCalls != 1 {
			t.Fatalf("checkCalls = %d, want 1", fake.checkCalls)
		}
		if m.Done() {
			t.Fatal("expected GitHub App prompt before Done()")
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt; got:\n%s", view)
		}
	})

	t.Run("LinearLabelTarget false skips check and finishes", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: false}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		if cmd != nil {
			t.Fatal("expected nil cmd when LinearLabelTarget is false")
		}
		if fake.checkCalls != 0 || fake.createCalls != 0 {
			t.Fatalf("calls = (check=%d, create=%d), want (0, 0)", fake.checkCalls, fake.createCalls)
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("LinearLabelTarget false still offers GitHub App prompt", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: false}
		m := newRepoAddForLinearLabels(fake, true)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "@acme/widgets", OriginUrl: "https://github.com/acme/widgets.git"},
		})
		if cmd != nil {
			t.Fatal("expected nil cmd when LinearLabelTarget is false")
		}
		if fake.checkCalls != 0 {
			t.Fatalf("checkCalls = %d, want 0", fake.checkCalls)
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "Install the Bossanova Github App on acme/widgets?") {
			t.Fatalf("expected GitHub App prompt; got:\n%s", view)
		}
	})

	t.Run("client unset skips phase and finishes", func(t *testing.T) {
		m := newRepoAddForLinearLabels(nil, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		if cmd != nil {
			t.Fatal("expected nil cmd when LinearLabelClient is unset")
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("configErr skips label phase and shows config notice", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo:      &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
			ConfigErr: errors.New("settings write failed"),
		})
		if cmd != nil {
			t.Fatal("expected nil cmd on configErr")
		}
		if fake.targetCalls != 0 || fake.checkCalls != 0 {
			t.Fatalf("calls = (target=%d, check=%d), want (0, 0)", fake.targetCalls, fake.checkCalls)
		}
		if view := stripANSI(m.View().Content); !strings.Contains(view, "saving its options failed") {
			t.Fatalf("expected config error notice; got:\n%s", view)
		}
		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if !m.Done() {
			t.Fatal("expected esc on config notice to finish add")
		}
	})
}

func TestRepoAddLinearLabels_ErrorsShowClassAndFixCommand_RepoSettings_AC274404(t *testing.T) {
	const secretKey = "lin_api_secret_do_not_leak_98765"

	t.Run("check error shows class and fix command without leaking key then completes", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target: true,
			checkErr: fakeRepoAddLinearError{
				class:  "unauthorized",
				detail: "Authorization " + secretKey + " rejected",
			},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", LinearApiKey: secretKey},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		if m.Done() {
			t.Fatal("expected warning notice before Done()")
		}
		plainNotice := stripANSI(m.View().Content)
		for _, want := range []string{
			"unauthorized",
			"boss init --merge --create-labels",
			"[esc] continue",
		} {
			if !strings.Contains(plainNotice, want) {
				t.Fatalf("error notice missing %q; view:\n%s", want, plainNotice)
			}
		}
		if strings.Contains(plainNotice, secretKey) {
			t.Fatalf("error notice leaked Linear API key; view:\n%s", plainNotice)
		}

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if !m.Done() {
			t.Fatalf("expected Done()=true after esc on notice; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("plain check error containing stored key never leaks key", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target:   true,
			checkErr: errors.New("network error with " + secretKey),
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", LinearApiKey: secretKey},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		plainNotice := stripANSI(m.View().Content)
		if strings.Contains(plainNotice, secretKey) {
			t.Fatalf("error notice leaked stored key; view:\n%s", plainNotice)
		}
		if !strings.Contains(plainNotice, "boss init --merge --create-labels") {
			t.Fatalf("error notice missing fix command; view:\n%s", plainNotice)
		}

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if !m.Done() {
			t.Fatal("expected Done()=true after esc on notice")
		}
	})

	t.Run("partial create failure lists created and failed with class and fix command then completes", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme Corp",
				Team:      "Engineering (ENG)",
				TeamID:    "team-eng-1",
				Missing:   []string{"agent-build", "epic"},
			},
			createRes: LinearLabelResult{
				Created: []string{"agent-build"},
				Failed: []LinearLabelFailure{
					{Name: "epic", Class: "forbidden"},
				},
			},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", LinearApiKey: secretKey},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		m, createCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(createCmd))

		plainResult := stripANSI(m.View().Content)
		for _, want := range []string{
			"created agent-build",
			"could not create epic (forbidden)",
			"boss init --merge --create-labels",
		} {
			if !strings.Contains(plainResult, want) {
				t.Fatalf("partial failure view missing %q; view:\n%s", want, plainResult)
			}
		}
		if strings.Contains(plainResult, secretKey) {
			t.Fatalf("partial failure view leaked key; view:\n%s", plainResult)
		}

		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if !m.Done() {
			t.Fatalf("expected Done()=true after continuing from partial failure; view:\n%s", stripANSI(m.View().Content))
		}
	})
}

func TestRepoAddLinearLabels_SanitizesTerminalEscapesAndControls(t *testing.T) {
	forbidden := []string{
		"\x1b[8m",
		"\x1b]8;",
		"\x1bP",
		"\x1b_",
		"\x1bX",
		"\x1b^",
		"\r",
		"\u009b",
		"https://evil.example",
		"dcs-payload",
		"apc-payload",
		"sos-payload",
		"pm-payload",
	}

	t.Run("confirmation prompt strips escape sequences and control chars from workspace and team", func(t *testing.T) {
		cleanFake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme Corp",
				Team:      "Engineering (ENG)",
				TeamID:    "team-1",
				Missing:   []string{"agent-build", "epic"},
			},
		}
		clean := newRepoAddForLinearLabels(cleanFake, false)
		clean, cleanCmd := updateRepoAddWithCmd(t, clean, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		clean = driveRepoAddMsgs(t, clean, collectNonSpinnerMsgs(cleanCmd))
		wantLines := strings.Count(clean.View().Content, "\n")

		craftedFake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme\x1b[8m\r\nCorp",
				Team:      "Eng\x1b]8;;https://evil.example\x07link\x1b]8;;\x07\n(ENG)",
				TeamID:    "team-1",
				Missing:   []string{"agent-build", "epic"},
			},
		}
		m := newRepoAddForLinearLabels(craftedFake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		raw := m.View().Content
		for _, bad := range forbidden {
			if strings.Contains(raw, bad) {
				t.Fatalf("confirmation view leaked %q; raw:\n%q", bad, raw)
			}
		}
		if gotLines := strings.Count(raw, "\n"); gotLines != wantLines {
			t.Fatalf("confirmation view newline count = %d, want %d; raw:\n%s", gotLines, wantLines, raw)
		}
	})

	t.Run("missing label names with escape sequences or control chars are refused without creating", func(t *testing.T) {
		craftedFake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme Corp",
				Team:      "Engineering (ENG)",
				TeamID:    "team-1",
				Missing: []string{
					"\x1b[8mhidden\x1b[0m\roverwrite\n\n[enter] skip",
					"\x1bPdcs-payload\x1b\\\x1b_apc-payload\x1b\\\x1bXsos-payload\x1b\\\x1b^pm-payload\x1b\\\u009b8mepic",
				},
			},
		}
		m := newRepoAddForLinearLabels(craftedFake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))

		raw := m.View().Content
		for _, bad := range forbidden {
			if strings.Contains(raw, bad) {
				t.Fatalf("notice view leaked %q; raw:\n%q", bad, raw)
			}
		}
		plain := stripANSI(raw)
		if !strings.Contains(plain, "invalid label name") || !strings.Contains(plain, linearLabelsFixCommand) {
			t.Fatalf("expected invalid label name notice with fix command; got:\n%s", plain)
		}
		if strings.Contains(plain, "[enter] create") {
			t.Fatalf("refused label must not show create prompt; got:\n%s", plain)
		}

		m, enterCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if enterCmd != nil {
			t.Fatal("expected nil cmd on enter in invalid-label notice")
		}
		if craftedFake.createCalls != 0 {
			t.Fatalf("createCalls = %d, want 0", craftedFake.createCalls)
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true after continuing from invalid-label notice; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("result and notice views strip escape sequences and control chars", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme",
				Team:      "Eng (ENG)",
				TeamID:    "team-1",
				Missing:   []string{"a", "b"},
			},
			createRes: LinearLabelResult{
				Created: []string{"\x1b[8mcreated\r\nline\x1b]8;;https://evil.example\x07x\x1b]8;;\x07"},
				Failed: []LinearLabelFailure{
					{
						Name:  "\x1bPdcs-payload\x1b\\bad\r\nlabel",
						Class: "\x1b_apc-payload\x1b\\forbidden\r\nspoof",
					},
				},
			},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, cmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(cmd))
		m, createCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(createCmd))

		rawResult := m.View().Content
		for _, bad := range forbidden {
			if strings.Contains(rawResult, bad) {
				t.Fatalf("result view leaked %q; raw:\n%q", bad, rawResult)
			}
		}
		if strings.Contains(rawResult, "\nline") || strings.Contains(rawResult, "\nspoof") {
			t.Fatalf("result view allowed embedded newline injection; raw:\n%q", rawResult)
		}

		noticeFake := &fakeRepoAddLinearLabels{
			target:   true,
			checkErr: fakeRepoAddLinearError{class: "\x1b[8munauthorized\r\n\x1bXsos-payload\x1b\\\x1b^pm-payload\x1b\\"},
		}
		nm := newRepoAddForLinearLabels(noticeFake, false)
		nm, ncmd := updateRepoAddWithCmd(t, nm, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets"},
		})
		nm = driveRepoAddMsgs(t, nm, collectNonSpinnerMsgs(ncmd))

		rawNotice := nm.View().Content
		for _, bad := range forbidden {
			if strings.Contains(rawNotice, bad) {
				t.Fatalf("notice view leaked %q; raw:\n%q", bad, rawNotice)
			}
		}
	})
}

type repoAddListingStubClient struct {
	repoAddStubClient
	listed  []*pb.Repo
	listErr error
}

func (s *repoAddListingStubClient) ListRepos(context.Context) ([]*pb.Repo, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.listed, nil
}

func TestRepoAddLinearLabels_RefreshesTrustAfterCommittedConfig(t *testing.T) {
	gap := LinearLabelGap{
		Workspace: "Acme Corp",
		Team:      "Engineering (ENG)",
		TeamID:    "team-1",
		Missing:   []string{"agent-build"},
	}

	t.Run("granting trust in committed config enters Linear label phase with refreshed repo", func(t *testing.T) {
		client := &repoAddListingStubClient{
			listed: []*pb.Repo{{Id: "repo-1", DisplayName: "widgets", IsTrusted: true}},
		}
		fake := &fakeRepoAddLinearLabels{
			targetFn: func(r *pb.Repo) bool { return r.GetIsTrusted() },
			checkGap: gap,
		}
		applier := &fakeCommittedConfigApplier{
			preview:  CommittedConfigPreview{Found: true, HasWrites: true, NeedsConfirmation: true, Text: "trust: true"},
			applyOut: "applied",
		}
		m := NewRepoAddModel(client, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetCommittedConfigApplier(applier)
		m.SetLinearLabels(fake)

		m, previewCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: false},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(previewCmd))

		m, applyCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		var labelCheckCmd tea.Cmd
		for _, msg := range collectNonSpinnerMsgs(applyCmd) {
			m, labelCheckCmd = updateRepoAddWithCmd(t, m, msg)
		}
		if labelCheckCmd == nil {
			t.Fatal("expected check command after committed config granted trust")
		}
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(labelCheckCmd))
		if fake.checkCalls != 1 || !fake.checkRepo.GetIsTrusted() {
			t.Fatalf("checkCalls=%d checkRepo.IsTrusted=%v, want 1 and true", fake.checkCalls, fake.checkRepo.GetIsTrusted())
		}
		if m.phase != repoAddPhaseLinearLabels || m.linearLabels.step != linearLabelsStepAsking {
			t.Fatalf("state = (%v, %v), want (linearLabels, asking)", m.phase, m.linearLabels.step)
		}
	})

	t.Run("revoking trust in committed config skips Linear label phase", func(t *testing.T) {
		client := &repoAddListingStubClient{
			listed: []*pb.Repo{{Id: "repo-1", DisplayName: "widgets", IsTrusted: false}},
		}
		fake := &fakeRepoAddLinearLabels{
			targetFn: func(r *pb.Repo) bool { return r.GetIsTrusted() },
			checkGap: gap,
		}
		applier := &fakeCommittedConfigApplier{
			preview:  CommittedConfigPreview{Found: true, HasWrites: true, NeedsConfirmation: false, Text: "trust: false"},
			applyOut: "applied",
		}
		m := NewRepoAddModel(client, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetCommittedConfigApplier(applier)
		m.SetLinearLabels(fake)

		m, previewCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: true},
		})
		var applyCmd tea.Cmd
		for _, msg := range collectNonSpinnerMsgs(previewCmd) {
			m, applyCmd = updateRepoAddWithCmd(t, m, msg)
		}
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(applyCmd))
		if fake.checkCalls != 0 {
			t.Fatalf("checkCalls = %d, want 0 after trust revoked", fake.checkCalls)
		}
		if !m.Done() {
			t.Fatalf("expected Done()=true after trust revoked; view:\n%s", stripANSI(m.View().Content))
		}
	})

	t.Run("ListRepos failure after committed apply fails closed and skips Linear labels", func(t *testing.T) {
		client := &repoAddListingStubClient{listErr: errors.New("daemon unavailable")}
		fake := &fakeRepoAddLinearLabels{
			targetFn: func(r *pb.Repo) bool { return r.GetIsTrusted() },
			checkGap: gap,
		}
		applier := &fakeCommittedConfigApplier{
			preview:  CommittedConfigPreview{Found: true, HasWrites: true, NeedsConfirmation: false, Text: "trust: false"},
			applyOut: "applied",
		}
		m := NewRepoAddModel(client, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetCommittedConfigApplier(applier)
		m.SetLinearLabels(fake)

		m, previewCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: true},
		})
		var applyCmd tea.Cmd
		for _, msg := range collectNonSpinnerMsgs(previewCmd) {
			m, applyCmd = updateRepoAddWithCmd(t, m, msg)
		}
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(applyCmd))
		if fake.targetCalls != 0 || fake.checkCalls != 0 {
			t.Fatalf("calls = (target=%d, check=%d), want (0, 0) on refresh failure", fake.targetCalls, fake.checkCalls)
		}
		if !m.Done() {
			t.Fatal("expected Done()=true after refresh failure")
		}
	})

	t.Run("committed apply error fails closed when continuing with esc", func(t *testing.T) {
		client := &repoAddListingStubClient{
			listed: []*pb.Repo{{Id: "repo-1", DisplayName: "widgets", IsTrusted: true}},
		}
		fake := &fakeRepoAddLinearLabels{
			targetFn: func(r *pb.Repo) bool { return r.GetIsTrusted() },
			checkGap: gap,
		}
		applier := &fakeCommittedConfigApplier{
			preview:  CommittedConfigPreview{Found: true, HasWrites: true, NeedsConfirmation: false, Text: "trust: false"},
			applyErr: errors.New("partial apply failure"),
		}
		m := NewRepoAddModel(client, context.Background())
		m.SetGitHubActions(fakeGitHubActions{})
		m.SetCommittedConfigApplier(applier)
		m.SetLinearLabels(fake)

		m, previewCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: true},
		})
		var applyCmd tea.Cmd
		for _, msg := range collectNonSpinnerMsgs(previewCmd) {
			m, applyCmd = updateRepoAddWithCmd(t, m, msg)
		}
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(applyCmd))
		m, escCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
		if escCmd != nil {
			t.Fatal("expected nil cmd on esc after committed apply error")
		}
		if fake.targetCalls != 0 || fake.checkCalls != 0 {
			t.Fatalf("calls = (target=%d, check=%d), want (0, 0) after apply error", fake.targetCalls, fake.checkCalls)
		}
		if !m.Done() {
			t.Fatal("expected Done()=true after esc on apply error")
		}
	})
}

func TestRepoAddLinearLabels_EscapeCancelsInFlightContext(t *testing.T) {
	t.Run("esc during creating cancels create context", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{
			target: true,
			checkGap: LinearLabelGap{
				Workspace: "Acme",
				Team:      "Eng (ENG)",
				TeamID:    "team-1",
				Missing:   []string{"agent-build", "epic"},
			},
		}
		m := newRepoAddForLinearLabels(fake, false)
		m, checkCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: true},
		})
		m = driveRepoAddMsgs(t, m, collectNonSpinnerMsgs(checkCmd))

		m, createCmd := updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if !strings.Contains(stripANSI(m.View().Content), "[esc] cancel") {
			t.Fatalf("creating view should advertise cancel; got:\n%s", stripANSI(m.View().Content))
		}
		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
		if !m.Done() {
			t.Fatal("expected Done()=true after esc during creating")
		}
		_ = collectNonSpinnerMsgs(createCmd)
		if fake.createCtx == nil || !errors.Is(fake.createCtx.Err(), context.Canceled) {
			t.Fatalf("createCtx.Err() = %v, want context.Canceled", fake.createCtx)
		}
	})

	t.Run("esc during checking cancels check context", func(t *testing.T) {
		fake := &fakeRepoAddLinearLabels{target: true}
		m := newRepoAddForLinearLabels(fake, false)
		m, checkCmd := updateRepoAddWithCmd(t, m, RepoRegisteredMsg{
			Repo: &pb.Repo{Id: "repo-1", DisplayName: "widgets", IsTrusted: true},
		})
		m, _ = updateRepoAddWithCmd(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
		if !m.Done() {
			t.Fatal("expected Done()=true after esc during checking")
		}
		_ = collectNonSpinnerMsgs(checkCmd)
		if fake.checkCtx == nil || !errors.Is(fake.checkCtx.Err(), context.Canceled) {
			t.Fatalf("checkCtx.Err() = %v, want context.Canceled", fake.checkCtx)
		}
	})
}
