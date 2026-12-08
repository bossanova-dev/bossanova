package setuppr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/rs/zerolog"
)

type setupBranchStub struct {
	result CommitResult
	err    error
	commit func()
}

func (s setupBranchStub) CommitSetupBranch(context.Context, CommitOptions) (CommitResult, error) {
	if s.commit != nil {
		s.commit()
	}
	return s.result, s.err
}

func (setupBranchStub) SetupBranchFiles(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}

type setupPRStub struct{ exists bool }

func (s setupPRStub) CreateDraftPR(_ context.Context, opts vcs.CreatePROpts) (*vcs.PRInfo, error) {
	if opts.Draft || opts.HeadBranch != BranchName {
		return nil, errors.New("wrong PR")
	}
	if s.exists {
		return nil, vcs.ErrPRAlreadyExists
	}
	return &vcs.PRInfo{Number: 42, URL: "https://github.com/acme/widgets/pull/42"}, nil
}
func (setupPRStub) ListOpenPRs(context.Context, string) ([]vcs.PRSummary, error) {
	return []vcs.PRSummary{{Number: 42, HeadBranch: BranchName, BaseBranch: "main"}}, nil
}

func TestOpenOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		changed, pushed, exists bool
		outcome                 Outcome
	}{
		{"created", true, true, false, Created}, {"updated", true, true, true, Updated}, {"current", true, false, true, Current}, {"base", false, false, false, UpToDate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Service{Branch: setupBranchStub{result: CommitResult{IsChanged: tc.changed, IsPushed: tc.pushed}}, PullRequests: setupPRStub{exists: tc.exists}}
			got, err := s.Open(t.Context(), Input{RepoID: "repo", RepoPath: t.TempDir(), OriginURL: "https://github.com/acme/widgets.git", BaseBranch: "main", Project: []byte("{}")})
			if err != nil || got.Outcome != tc.outcome || len(got.FilePaths) != 1 || len(got.Warnings) != 1 {
				t.Fatalf("result=%+v error=%v", got, err)
			}
			if tc.changed && got.PRURL != "https://github.com/acme/widgets/pull/42" {
				t.Fatalf("URL=%s", got.PRURL)
			}
		})
	}
}
func TestConfigSources(t *testing.T) {
	for _, data := range []string{"{}", "[]", "null", "invalid"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		got, _, err := Collect(t.Context(), ConfigSources(dir, []byte("{}")))
		if data == "{}" {
			if err != nil || len(got) != 2 || string(got[1].Content) != data {
				t.Fatalf("got=%+v err=%v", got, err)
			}
		} else if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("%q err=%v", data, err)
		}
	}
}

func TestConfigSourcesConfinesSkillsSymlink(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(map[bool]string{false: "inside", true: "outside"}[external], func(t *testing.T) {
			dir := t.TempDir()
			targetDir := dir
			if external {
				targetDir = t.TempDir()
			}
			target := filepath.Join(targetDir, "skills.json")
			if err := os.WriteFile(target, []byte("{\"private\":true}"), 0600); err != nil {
				t.Fatal(err)
			}
			link := "skills.json"
			if external {
				link = target
			}
			if err := os.Symlink(link, filepath.Join(dir, ".boss-skills.json")); err != nil {
				t.Fatal(err)
			}
			files, _, err := Collect(t.Context(), ConfigSources(dir, []byte("{}")))
			if external {
				if !errors.Is(err, ErrPrecondition) || files != nil {
					t.Fatalf("external source accepted: files=%v err=%v", files, err)
				}
			} else if err != nil || len(files) != 2 {
				t.Fatalf("in-checkout source rejected: files=%v err=%v", files, err)
			}
		})
	}
}
func TestOpenSerializesRepository(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		var active atomic.Int32
		s := Service{Branch: setupBranchStub{commit: func() {
			if active.Add(1) != 1 {
				t.Error("overlapping branch operations")
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
		}}, PullRequests: setupPRStub{}}
		in := Input{RepoID: "same", RepoPath: t.TempDir(), Project: []byte("{}")}
		first := safego.Go(zerolog.Nop(), func() {
			if _, err := s.Open(t.Context(), in); err != nil {
				t.Error(err)
			}
		})
		<-entered
		second := safego.Go(zerolog.Nop(), func() {
			if _, err := s.Open(t.Context(), in); err != nil {
				t.Error(err)
			}
		})
		synctest.Wait()
		if len(entered) != 0 {
			t.Fatal("second operation acquired held gate")
		}
		release <- struct{}{}
		<-entered
		release <- struct{}{}
		<-first
		<-second
	})
}

type captureBranch struct {
	files      ChangeSet
	carried    []string
	carriedErr error
	commits    int
}

func (c *captureBranch) CommitSetupBranch(_ context.Context, opts CommitOptions) (CommitResult, error) {
	c.files = opts.Files
	c.commits++
	return CommitResult{IsChanged: true, IsPushed: true}, nil
}

func (c *captureBranch) SetupBranchFiles(context.Context, string, string, string) ([]string, error) {
	return c.carried, c.carriedErr
}

func TestOpenInclude_BossInit_AC268401(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "setup.sh"), []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	branch := &captureBranch{}
	s := Service{Branch: branch, PullRequests: setupPRStub{}}
	got, err := s.Open(t.Context(), Input{RepoID: "repo", RepoPath: dir, BaseBranch: "main", Project: []byte("{}"), IncludePaths: []string{"scripts/setup.sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.FilePaths, "scripts/setup.sh") || !slices.Contains(got.FilePaths, ".boss-project.json") {
		t.Fatalf("file paths=%v", got.FilePaths)
	}
	idx := slices.IndexFunc(branch.files, func(f File) bool { return f.Path == "scripts/setup.sh" })
	if idx < 0 || string(branch.files[idx].Content) != "#!/bin/sh\n" {
		t.Fatalf("committed files=%+v", branch.files)
	}
}

func TestIncludeSourceRejectsUnsafePaths_BossInit_AC268401(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	for name, data := range map[string]string{"ok.txt": "ok", ".boss-skills.json": "{}", outside: "secret"} {
		target := name
		if !filepath.IsAbs(name) {
			target = filepath.Join(dir, name)
		}
		if err := os.WriteFile(target, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, MaxIncludeBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ok.txt", filepath.Join(dir, "inside-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outside-link")); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{
		{""}, {outside}, {"../ok.txt"}, {"./ok.txt"}, {"a/../ok.txt"}, {".git/config"}, {".git"},
		{".boss-skills.json"}, {".boss-project.json"}, {"ok.txt", "ok.txt"}, {"missing.txt"},
		{"subdir"}, {"inside-link"}, {"outside-link"}, {"big.bin"},
	} {
		files, _, err := Collect(t.Context(), []Source{IncludeSource(dir, paths)})
		if !errors.Is(err, ErrPrecondition) || files != nil {
			t.Fatalf("%q accepted: files=%v err=%v", paths, files, err)
		}
	}
	files, _, err := Collect(t.Context(), []Source{IncludeSource(dir, []string{"ok.txt"})})
	if err != nil || len(files) != 1 || string(files[0].Content) != "ok" {
		t.Fatalf("files=%+v err=%v", files, err)
	}
}

func TestOpenRejectsUnsafeIncludeBeforeCommitting(t *testing.T) {
	branch := &captureBranch{}
	s := Service{Branch: branch, PullRequests: setupPRStub{}}
	_, err := s.Open(t.Context(), Input{RepoID: "repo", RepoPath: t.TempDir(), BaseBranch: "main", Project: []byte("{}"), IncludePaths: []string{"../escape"}})
	if !errors.Is(err, ErrPrecondition) || branch.files != nil {
		t.Fatalf("err=%v committed=%v", err, branch.files)
	}
}

func TestOpenRefusesUnnamedCarriedFiles_BossInit_AC268402(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "serve.sh"), []byte("#!/bin/sh\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	branch := &captureBranch{carried: []string{".boss-project.json", ".boss-skills.json", "serve.sh", "gone.sh"}}
	s := Service{Branch: branch, PullRequests: setupPRStub{}}
	in := Input{RepoID: "repo", RepoPath: dir, BaseBranch: "main", Project: []byte("{}")}
	got, err := s.Open(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != NeedsIncludes || !slices.Equal(got.CarriedPaths, []string{"serve.sh"}) || got.BranchName != BranchName || branch.commits != 0 {
		t.Fatalf("result=%+v commits=%d", got, branch.commits)
	}
	if !slices.ContainsFunc(got.Warnings, func(w string) bool { return strings.HasPrefix(w, "gone.sh ") }) {
		t.Fatalf("missing file dropped silently: warnings=%v", got.Warnings)
	}
	if err = os.Chmod(filepath.Join(dir, "serve.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	in.IncludePaths = []string{"serve.sh"}
	if got, err = s.Open(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if got.Outcome != Created || len(got.CarriedPaths) != 0 || !slices.Equal(got.FilePaths, []string{".boss-project.json", "serve.sh"}) {
		t.Fatalf("named carried file: result=%+v", got)
	}
	if !slices.ContainsFunc(got.Warnings, func(w string) bool { return strings.HasPrefix(w, "gone.sh ") }) {
		t.Fatalf("missing file dropped silently: warnings=%v", got.Warnings)
	}
}

func TestOpenStopsWhenTheSetupBranchCannotBeRead(t *testing.T) {
	branch := &captureBranch{carriedErr: errors.New("fetch failed")}
	s := Service{Branch: branch, PullRequests: setupPRStub{}}
	if _, err := s.Open(t.Context(), Input{RepoID: "repo", RepoPath: t.TempDir(), BaseBranch: "main", Project: []byte("{}")}); err == nil || branch.commits != 0 {
		t.Fatalf("err=%v commits=%d", err, branch.commits)
	}
}
