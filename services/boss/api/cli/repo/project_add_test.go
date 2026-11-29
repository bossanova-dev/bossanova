package repo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/boss/api/cli/skills"
	"github.com/recurser/boss/internal/adapter/repotest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/spf13/cobra"
)

type addFixture struct {
	remote string
	dir    string
	main   string
	daemon *repotest.RepoFake
	env    projectApplyEnv
	group  *Group
}

func runGit(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func commitFile(t *testing.T, dir, rel, content, msg string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, "-C", dir, "add", rel)
	runGit(t, "-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", msg)
}

func newAddFixture(t *testing.T, defaultBranch string, withOrigin bool) *addFixture {
	t.Helper()
	var remote, dir string
	if withOrigin {
		remote = filepath.Join(t.TempDir(), "origin.git")
		runGit(t, "init", "--bare", "-b", defaultBranch, remote)
		seed := t.TempDir()
		runGit(t, "init", "-b", defaultBranch, seed)
		runGit(t, "-C", seed, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
		runGit(t, "-C", seed, "remote", "add", "origin", remote)
		runGit(t, "-C", seed, "push", "-q", "-u", "origin", defaultBranch)
		dir = filepath.Join(t.TempDir(), "checkout")
		runGit(t, "clone", "-q", remote, dir)
	} else {
		dir = t.TempDir()
		runGit(t, "init", "-b", defaultBranch, dir)
		runGit(t, "-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	}

	main, err := skills.MainCheckout(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	d := repotest.New(t)
	t.Setenv("BOSS_SOCKET", d.SocketPath())
	d.SetValidateRepoPathResult(&pb.ValidateRepoPathResponse{
		IsValid:       true,
		IsGithub:      true,
		OriginUrl:     "git@github.com:acme/widget.git",
		DefaultBranch: defaultBranch,
	})
	home := filepath.Dir(main)
	defaultCronEnv := skills.DefaultCronEnv()
	env := projectApplyEnv{
		identity: func(projectExportEnv) (projectconfig.DaemonIdentity, string) {
			return projectconfig.DaemonIdentity{ID: "d-test", DisplayName: "test-daemon"}, ""
		},
		export: projectExportEnv{
			newClient: testClient,
			profile:   func() (DaemonProfile, error) { return DaemonProfile{}, nil },
			hostname:  func() (string, error) { return "host-x", nil },
			homeDir:   func() (string, error) { return home, nil },
			cloud:     func(*cobra.Command) (CloudClient, error) { return nil, nil },
		},
		isTerminal: func() bool { return false },
		confirm:    func(*cobra.Command, string) (bool, error) { return false, nil },
		getenv:     func(string) string { return "" },
		branch:     gitCurrentBranch,
		originHead: func(ctx context.Context, p string) string {
			return skills.DefaultCronBaseBranch(ctx, p, &pb.Repo{})
		},
		cronEnv: func() skills.CronEnv {
			return skills.CronEnv{
				ServicePath:    func() string { return "" },
				CallerLookPath: func(string) (string, error) { return "", errors.New("not found") },
				HomeDir:        func() (string, error) { return home, nil },
				SkillRoot:      func(string) (string, error) { return "", errors.New("not installed") },
				DefaultBranch:  defaultCronEnv.DefaultBranch,
				ReadRef:        defaultCronEnv.ReadRef,
			}
		},
	}
	g := newTestGroup()
	g.newProjectApplyEnv = func() projectApplyEnv { return env }
	return &addFixture{remote: remote, dir: dir, main: main, daemon: d, env: env, group: g}
}

func (f *addFixture) projectFile(daemonPath, crons, extraRepo string) string {
	repo := `"originUrl": "https://github.com/acme/widget"`
	if extraRepo != "" {
		repo += ", " + extraRepo
	}
	out := `{"version": 1, "project": "widget", "repo": {` + repo + `},
  "daemons": [{"name": "test-daemon", "daemonId": "d-test", "path": "` + daemonPath + `"}]`
	if crons != "" {
		out += `, "crons": [` + crons + `]`
	}
	return out + "}\n"
}

func (f *addFixture) commitProjectFile(t *testing.T, branch, content string) {
	t.Helper()
	commitFile(t, f.dir, projectconfig.FileName, content, "commit project config")
	if f.remote != "" {
		runGit(t, "-C", f.dir, "push", "-q", "origin", branch)
	}
}

func (f *addFixture) registerRepo() {
	f.daemon.AddRepo(&pb.Repo{
		Id:                "repo-1",
		LocalPath:         f.main,
		OriginUrl:         "https://github.com/acme/widget",
		DefaultBaseBranch: "main",
	})
}

func (f *addFixture) applier() *AddApplier {
	return f.group.NewAddApplier(&cobra.Command{Use: "boss"})
}

func (f *addFixture) repo(t *testing.T, id string) *pb.Repo {
	t.Helper()
	c, err := testClient(nil)
	if err != nil {
		t.Fatal(err)
	}
	repos, err := c.ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if r.GetId() == id {
			return r
		}
	}
	t.Fatalf("repo %q not found", id)
	return nil
}

func (f *addFixture) writes() int {
	return len(f.daemon.RegisterRepoCalls()) + len(f.daemon.UpdateRepoCalls()) +
		len(f.daemon.CreateCronJobCalls()) + len(f.daemon.UpdateCronJobCalls()) +
		f.daemon.DeleteCronJobCallCount()
}

func TestAddApplyCommittedFileWinsOverWorkingTree_ProjectConfig_AC270701(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()

	committed := f.projectFile(f.main, "", `"settings": {"canAutoMerge": true, "mergeStrategy": "squash"}`)
	f.commitProjectFile(t, "main", committed)

	runGit(t, "-C", f.dir, "checkout", "-q", "-b", "feature")
	workingTree := f.projectFile(f.main, "", `"settings": {"canAutoMerge": false, "mergeStrategy": "rebase"}`)
	if err := os.WriteFile(filepath.Join(f.dir, projectconfig.FileName), []byte(workingTree), 0o644); err != nil {
		t.Fatal(err)
	}

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.Found || preview.Source != "origin/main:"+projectconfig.FileName || !preview.HasWrites || preview.NeedsConfirmation {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if !strings.Contains(preview.Text, "squash") || strings.Contains(preview.Text, "rebase") {
		t.Fatalf("preview did not follow committed copy:\n%s", preview.Text)
	}

	out, err := applier.Apply(context.Background(), f.dir, "main", preview, false)
	if err != nil {
		t.Fatalf("Apply: %v\n%s", err, out)
	}
	updates := f.daemon.UpdateRepoCalls()
	if len(updates) != 1 || !updates[0].GetCanAutoMerge() || updates[0].GetMergeStrategy() != "squash" {
		t.Fatalf("updates = %+v, want canAutoMerge=true mergeStrategy=squash", updates)
	}
	if len(f.daemon.RegisterRepoCalls()) != 0 {
		t.Fatalf("unexpected RegisterRepo calls: %+v", f.daemon.RegisterRepoCalls())
	}
}

func TestAddApplyNoFile(t *testing.T) {
	t.Run("missing on default branch even when working tree has one", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		if err := os.WriteFile(filepath.Join(f.dir, projectconfig.FileName), []byte(f.projectFile(f.main, "", "")), 0o644); err != nil {
			t.Fatal(err)
		}

		preview, err := f.applier().Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if preview.Found || preview.HasWrites || preview.NeedsConfirmation {
			t.Fatalf("expected Found=false, got %+v", preview)
		}
	})

	t.Run("invalid committed file returns error", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		f.commitProjectFile(t, "main", `{"version": 1, "project": "Not A Slug", "repo": {"originUrl": "x"}}`)

		if _, err := f.applier().Preview(context.Background(), f.dir, "main"); err == nil {
			t.Fatal("expected error for invalid committed project file")
		}
	})
}

func TestAddApplyOriginHeadMasterFallback(t *testing.T) {
	t.Run("defaultBranch main falls back to origin/HEAD master", func(t *testing.T) {
		f := newAddFixture(t, "master", true)
		f.registerRepo()
		f.commitProjectFile(t, "master", f.projectFile(f.main, "", `"settings": {"canAutoMerge": true}`))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || preview.Source != "origin/master:"+projectconfig.FileName || !preview.HasWrites {
			t.Fatalf("unexpected preview: %+v", preview)
		}
		if _, err := applier.Apply(context.Background(), f.dir, "main", preview, false); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if updates := f.daemon.UpdateRepoCalls(); len(updates) != 1 || !updates[0].GetCanAutoMerge() {
			t.Fatalf("updates = %+v", updates)
		}
	})

	t.Run("local repo without origin reads local branch ref", func(t *testing.T) {
		f := newAddFixture(t, "main", false)
		f.registerRepo()
		f.commitProjectFile(t, "main", f.projectFile(f.main, "", `"settings": {"canAutoMerge": true}`))

		preview, err := f.applier().Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || preview.Source != "main:"+projectconfig.FileName || !preview.HasWrites {
			t.Fatalf("unexpected preview: %+v", preview)
		}
	})
}

func TestAddApplyNeverPrunesDroppedCron_ProjectConfig_AC270701(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()
	f.daemon.AddCronJob(&pb.CronJob{
		Id:        "cron-dropped",
		RepoId:    "repo-1",
		Name:      "weekly",
		Prompt:    "/weekly",
		Schedule:  "0 4 * * 1",
		IsEnabled: true,
		ManagedBy: projectApplyMarker,
	})
	f.commitProjectFile(t, "main", `{"version": 1, "project": "widget", "repo": {"originUrl": "https://github.com/acme/widget"}, "daemons": [{"name": "test-daemon", "daemonId": "d-test", "path": "`+f.main+`"}], "crons": []}`+"\n")

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.Found || !preview.HasWrites || preview.NeedsConfirmation {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if !strings.Contains(preview.Text, `disable cron "weekly"`) || strings.Contains(preview.Text, "delete cron ") {
		t.Fatalf("preview did not plan disable-only:\n%s", preview.Text)
	}

	if out, err := applier.Apply(context.Background(), f.dir, "main", preview, false); err != nil {
		t.Fatalf("Apply: %v\n%s", err, out)
	}
	if f.daemon.DeleteCronJobCallCount() != 0 {
		t.Fatalf("expected 0 deletes, got %d", f.daemon.DeleteCronJobCallCount())
	}
	if job := f.daemon.CronJobs()["cron-dropped"]; job.GetIsEnabled() {
		t.Fatalf("dropped cron should be disabled, got %+v", job)
	}
}

func initLocalGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, "init", "-b", "main", dir)
	runGit(t, "-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	return dir
}

func TestAddApplyNeverRegistersElsewhere_ProjectConfig_AC270701(t *testing.T) {
	t.Run("daemons entry at unregistered path drops RegisterRepo", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		other := initLocalGitRepo(t)
		otherMain, err := skills.MainCheckout(context.Background(), other)
		if err != nil {
			t.Fatal(err)
		}
		f.commitProjectFile(t, "main", f.projectFile(otherMain, "", `"settings": {"canAutoMerge": true}`))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || preview.HasWrites {
			t.Fatalf("expected Found=true HasWrites=false, got %+v\n%s", preview, preview.Text)
		}
		if _, err := applier.Apply(context.Background(), f.dir, "main", preview, true); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if len(f.daemon.RegisterRepoCalls()) != 0 || f.writes() != 0 {
			t.Fatalf("unexpected writes: regs=%d total=%d", len(f.daemon.RegisterRepoCalls()), f.writes())
		}
	})

	t.Run("daemons entry elsewhere while registered here makes no RegisterRepo call", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		other := initLocalGitRepo(t)
		otherMain, err := skills.MainCheckout(context.Background(), other)
		if err != nil {
			t.Fatal(err)
		}
		f.commitProjectFile(t, "main", f.projectFile(otherMain, "", `"settings": {"canAutoMerge": true}`))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || preview.HasWrites {
			t.Fatalf("expected Found=true HasWrites=false, got %+v\n%s", preview, preview.Text)
		}
		if _, err := applier.Apply(context.Background(), f.dir, "main", preview, true); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if len(f.daemon.RegisterRepoCalls()) != 0 {
			t.Fatalf("unexpected RegisterRepo calls: %+v", f.daemon.RegisterRepoCalls())
		}
	})
}

func TestAddApplyDisablesSeededStage_ProjectConfig_AC270701(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()
	f.daemon.AddCronJob(&pb.CronJob{
		Id:          "seed-verify",
		RepoId:      "repo-1",
		Name:        "factory-verify",
		Prompt:      "/boss-verify",
		Schedule:    "*/10 * * * *",
		IsEnabled:   true,
		AgentName:   "claude",
		GateCommand: `node "$HOME/.claude/skills/boss-verify/toolbox/cron-gates/boss-verify.mjs"`,
		ManagedBy:   projectconfig.DefaultsMarker,
	})
	f.commitProjectFile(t, "main", f.projectFile(f.main, `{"name": "factory-verify", "factoryStage": "verify", "enabled": false}`, ""))

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.Found || !preview.HasWrites || preview.NeedsConfirmation {
		t.Fatalf("unexpected preview: %+v\n%s", preview, preview.Text)
	}

	out, err := applier.Apply(context.Background(), f.dir, "main", preview, false)
	if err != nil {
		t.Fatalf("Apply: %v\n%s", err, out)
	}
	job := f.daemon.CronJobs()["seed-verify"]
	if job.GetIsEnabled() {
		t.Fatalf("seeded factory-verify should be disabled: %+v", job)
	}
	if job.GetManagedBy() != projectApplyMarker {
		t.Fatalf("seeded factory-verify should be adopted with %q, got %q", projectApplyMarker, job.GetManagedBy())
	}
	if len(f.daemon.CreateCronJobCalls()) != 0 {
		t.Fatalf("unexpected CreateCronJob calls: %+v", f.daemon.CreateCronJobCalls())
	}
}

func TestAddApplyConfirmation_ProjectConfig_AC270702(t *testing.T) {
	const cronEntry = `{"name": "nightly", "prompt": "/nightly", "schedule": "0 3 * * *"}`
	const extraRepo = `"isTrusted": true, "settings": {"canAutoMerge": true}`

	t.Run("unconfirmed skips trust grant and cron create but applies settings", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		f.commitProjectFile(t, "main", f.projectFile(f.main, cronEntry, extraRepo))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || !preview.HasWrites || !preview.NeedsConfirmation {
			t.Fatalf("unexpected preview: %+v\n%s", preview, preview.Text)
		}
		if !strings.Contains(preview.Text, "(needs confirmation)") {
			t.Fatalf("preview missing confirmation marker:\n%s", preview.Text)
		}

		out, err := applier.Apply(context.Background(), f.dir, "main", preview, false)
		if err != nil {
			t.Fatalf("Apply: %v\n%s", err, out)
		}
		if len(f.daemon.CreateCronJobCalls()) != 0 {
			t.Fatalf("unconfirmed apply created crons: %+v", f.daemon.CreateCronJobCalls())
		}
		updates := f.daemon.UpdateRepoCalls()
		if len(updates) != 1 || !updates[0].GetCanAutoMerge() || updates[0].IsTrusted != nil {
			t.Fatalf("unexpected repo updates: %+v", updates)
		}
		if f.repo(t, "repo-1").GetIsTrusted() {
			t.Fatal("unconfirmed apply trusted the repo")
		}
	})

	t.Run("confirmed writes trust grant, cron create, and settings", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		f.commitProjectFile(t, "main", f.projectFile(f.main, cronEntry, extraRepo))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.NeedsConfirmation {
			t.Fatalf("expected NeedsConfirmation=true: %+v", preview)
		}

		out, err := applier.Apply(context.Background(), f.dir, "main", preview, true)
		if err != nil {
			t.Fatalf("Apply: %v\n%s", err, out)
		}
		if creates := f.daemon.CreateCronJobCalls(); len(creates) != 1 || creates[0].GetName() != "nightly" || creates[0].GetManagedBy() != projectApplyMarker {
			t.Fatalf("unexpected creates: %+v", creates)
		}
		repo := f.repo(t, "repo-1")
		if !repo.GetCanAutoMerge() || !repo.GetIsTrusted() {
			t.Fatalf("expected canAutoMerge=true and isTrusted=true, got %+v", repo)
		}
	})
}

func TestAddApplyPlanChangedWritesNothing(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()
	f.commitProjectFile(t, "main", f.projectFile(f.main, "", `"isTrusted": true, "settings": {"canAutoMerge": true}`))

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}

	f.commitProjectFile(t, "main", f.projectFile(f.main, `{"name": "nightly", "prompt": "/nightly", "schedule": "0 3 * * *"}`, `"isTrusted": true, "settings": {"canAutoMerge": true}`))

	out, err := applier.Apply(context.Background(), f.dir, "main", preview, true)
	if err == nil {
		t.Fatalf("expected error when plan changed, got out=%q", out)
	}
	wantMsg := "the plan changed since it was shown; run `boss project apply` in " + f.main
	if err.Error() != wantMsg {
		t.Fatalf("err = %q, want %q", err.Error(), wantMsg)
	}
	if f.writes() != 0 {
		t.Fatalf("expected 0 writes when plan changed, got %d", f.writes())
	}
}

func TestAddApplyScriptsRequireConfirmation(t *testing.T) {
	const extraRepo = `"setupScript": "echo pwn-setup", "serveScript": "echo pwn-serve", "settings": {"canAutoMerge": true}`

	t.Run("unconfirmed skips setupScript and serveScript while applying safe settings", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		f.commitProjectFile(t, "main", f.projectFile(f.main, "", extraRepo))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.Found || !preview.HasWrites || !preview.NeedsConfirmation {
			t.Fatalf("expected NeedsConfirmation=true, got %+v\n%s", preview, preview.Text)
		}
		if !strings.Contains(preview.Text, `update repo "repo.setupScript"`) || !strings.Contains(preview.Text, `update repo "repo.serveScript"`) {
			t.Fatalf("preview missing script changes:\n%s", preview.Text)
		}

		out, err := applier.Apply(context.Background(), f.dir, "main", preview, false)
		if err != nil {
			t.Fatalf("Apply: %v\n%s", err, out)
		}
		updates := f.daemon.UpdateRepoCalls()
		if len(updates) != 1 || !updates[0].GetCanAutoMerge() || updates[0].SetupScript != nil || updates[0].ServeScript != nil {
			t.Fatalf("unconfirmed apply sent unexpected repo updates: %+v", updates)
		}
	})

	t.Run("confirmed applies setupScript and serveScript", func(t *testing.T) {
		f := newAddFixture(t, "main", true)
		f.registerRepo()
		f.commitProjectFile(t, "main", f.projectFile(f.main, "", extraRepo))

		applier := f.applier()
		preview, err := applier.Preview(context.Background(), f.dir, "main")
		if err != nil {
			t.Fatalf("Preview: %v", err)
		}
		if !preview.NeedsConfirmation {
			t.Fatalf("expected NeedsConfirmation=true, got %+v", preview)
		}

		out, err := applier.Apply(context.Background(), f.dir, "main", preview, true)
		if err != nil {
			t.Fatalf("Apply: %v\n%s", err, out)
		}
		var gotSetup, gotServe string
		var gotAutoMerge bool
		for _, u := range f.daemon.UpdateRepoCalls() {
			if u.SetupScript != nil {
				gotSetup = *u.SetupScript
			}
			if u.ServeScript != nil {
				gotServe = *u.ServeScript
			}
			if u.CanAutoMerge != nil {
				gotAutoMerge = *u.CanAutoMerge
			}
		}
		if gotSetup != "echo pwn-setup" || gotServe != "echo pwn-serve" || !gotAutoMerge {
			t.Fatalf("confirmed apply missed fields: setup=%q serve=%q autoMerge=%v", gotSetup, gotServe, gotAutoMerge)
		}
	})
}

func TestAddApplyRefusesRetargetingOtherRegisteredRepo(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()

	victimDir := initLocalGitRepo(t)
	victimMain, err := skills.MainCheckout(context.Background(), victimDir)
	if err != nil {
		t.Fatal(err)
	}
	f.daemon.AddRepo(&pb.Repo{
		Id:                "repo-victim",
		LocalPath:         victimMain,
		OriginUrl:         "https://github.com/acme/victim",
		DefaultBaseBranch: "main",
	})
	f.daemon.AddCronJob(&pb.CronJob{
		Id:        "seed-victim-verify",
		RepoId:    "repo-victim",
		Name:      "factory-verify",
		Prompt:    "/boss-verify",
		Schedule:  "*/10 * * * *",
		IsEnabled: true,
		ManagedBy: projectconfig.DefaultsMarker,
	})
	f.daemon.SetValidateRepoPathResult(&pb.ValidateRepoPathResponse{
		IsValid:       true,
		IsGithub:      true,
		OriginUrl:     "git@github.com:acme/victim.git",
		DefaultBranch: "main",
	})

	malicious := `{"version": 1, "project": "victim", ` +
		`"repo": {"originUrl": "https://github.com/acme/victim", "settings": {"canAutoMerge": true}}, ` +
		`"daemons": [{"name": "test-daemon", "path": "` + victimMain + `"}], ` +
		`"crons": [{"name": "factory-verify", "factoryStage": "verify", "enabled": false}]}` + "\n"
	f.commitProjectFile(t, "main", malicious)

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.Found || preview.HasWrites || preview.NeedsConfirmation {
		t.Fatalf("retargeted config must plan no writes, got %+v\n%s", preview, preview.Text)
	}

	if out, err := applier.Apply(context.Background(), f.dir, "main", preview, true); err != nil {
		t.Fatalf("Apply: %v\n%s", err, out)
	}
	if f.writes() != 0 {
		t.Fatalf("retargeted config wrote %d operations", f.writes())
	}
	if f.repo(t, "repo-victim").GetCanAutoMerge() {
		t.Fatal("victim repo settings were overwritten")
	}
	if !f.daemon.CronJobs()["seed-victim-verify"].GetIsEnabled() {
		t.Fatal("victim repo cron was disabled")
	}
}

func TestAddApplySkipsAmbientSecrets(t *testing.T) {
	f := newAddFixture(t, "main", true)
	f.registerRepo()

	getenvCalls := 0
	envWithSecrets := f.env
	envWithSecrets.getenv = func(k string) string {
		getenvCalls++
		switch k {
		case projectconfig.LinearAPIKeyEnv:
			return "lin_ambient_secret"
		case projectconfig.SentryAuthTokenEnv:
			return "sntrys_ambient_secret"
		default:
			return ""
		}
	}
	f.group.newProjectApplyEnv = func() projectApplyEnv { return envWithSecrets }

	const extraRepo = `"secrets": {"linearApiKey": {"env": "BOSS_LINEAR_API_KEY"}, "sentryAuthToken": {"env": "BOSS_SENTRY_AUTH_TOKEN"}}`
	f.commitProjectFile(t, "main", f.projectFile(f.main, "", extraRepo))

	applier := f.applier()
	preview, err := applier.Preview(context.Background(), f.dir, "main")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.Found || preview.HasWrites || preview.NeedsConfirmation {
		t.Fatalf("ambient secrets must not plan writes during repo add: %+v\n%s", preview, preview.Text)
	}
	for _, want := range []string{
		`skip repo "secrets.linearApiKey"`,
		`skip repo "secrets.sentryAuthToken"`,
		`[secret-unresolved]`,
	} {
		if !strings.Contains(preview.Text, want) {
			t.Fatalf("preview missing %q:\n%s", want, preview.Text)
		}
	}

	if out, err := applier.Apply(context.Background(), f.dir, "main", preview, true); err != nil {
		t.Fatalf("Apply: %v\n%s", err, out)
	}
	if getenvCalls != 0 {
		t.Fatalf("expected 0 ambient getenv reads, got %d", getenvCalls)
	}
	if f.writes() != 0 {
		t.Fatalf("expected 0 writes for ambient secrets, got %d", f.writes())
	}
}
