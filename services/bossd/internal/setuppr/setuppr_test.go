package setuppr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
