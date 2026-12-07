// Package setuppr collects portable repository setup and publishes its pull request.
package setuppr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/domain/keyedgate"
)

const BranchName = "bossanova/setup"

var ErrPrecondition = errors.New("setup precondition")

type File struct {
	Path    string
	Content []byte
}
type ChangeSet []File
type Source func(context.Context) (ChangeSet, []string, error)

func Collect(ctx context.Context, sources []Source) (ChangeSet, []string, error) {
	var files ChangeSet
	var warnings []string
	for _, source := range sources {
		next, notes, err := source(ctx)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, next...)
		warnings = append(warnings, notes...)
	}
	return files, warnings, nil
}

func ConfigSources(repoPath string, project []byte) []Source {
	return []Source{
		func(context.Context) (ChangeSet, []string, error) {
			return ChangeSet{{Path: ".boss-project.json", Content: project}}, nil, nil
		},
		func(context.Context) (ChangeSet, []string, error) {
			root, err := os.OpenRoot(repoPath)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: open checkout: %v", ErrPrecondition, err)
			}
			defer func() { _ = root.Close() }()
			data, err := root.ReadFile(".boss-skills.json")
			if errors.Is(err, os.ErrNotExist) {
				return nil, []string{".boss-skills.json is absent; skills continue to resolve by detection"}, nil
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%w: read .boss-skills.json: %v", ErrPrecondition, err)
			}
			var object map[string]json.RawMessage
			if err = json.Unmarshal(data, &object); err != nil || object == nil {
				return nil, nil, fmt.Errorf("%w: .boss-skills.json must contain a JSON object", ErrPrecondition)
			}
			return ChangeSet{{Path: ".boss-skills.json", Content: data}}, nil, nil
		},
	}
}

type CommitOptions struct {
	RepoPath, BaseBranch, Branch, Message string
	Files                                 ChangeSet
}
type CommitResult struct {
	IsChanged, IsPushed bool
	HeadSHA             string
	Skipped             []string
}
type Branch interface {
	CommitSetupBranch(context.Context, CommitOptions) (CommitResult, error)
}
type PullRequests interface {
	CreateDraftPR(context.Context, vcs.CreatePROpts) (*vcs.PRInfo, error)
	ListOpenPRs(context.Context, string) ([]vcs.PRSummary, error)
}
type Outcome int

const (
	Created Outcome = iota + 1
	Updated
	Current
	UpToDate
)

type Input struct {
	RepoID, RepoPath, OriginURL, BaseBranch string
	Project                                 []byte
	Warnings                                []string
}
type Result struct {
	Outcome             Outcome
	PRURL               string
	PRNumber            int
	BranchName          string
	FilePaths, Warnings []string
}
type Service struct {
	Branch       Branch
	PullRequests PullRequests
	gates        keyedgate.Registry
}

func (s *Service) Open(ctx context.Context, in Input) (Result, error) {
	release, _, err := s.gates.Acquire(ctx, in.RepoID, 20*time.Minute)
	if err != nil {
		return Result{}, err
	}
	defer release()
	files, warnings, err := Collect(ctx, ConfigSources(in.RepoPath, in.Project))
	if err != nil {
		return Result{}, err
	}
	result := Result{BranchName: BranchName, Warnings: append(in.Warnings, warnings...)}
	committed, err := s.Branch.CommitSetupBranch(ctx, CommitOptions{RepoPath: in.RepoPath, BaseBranch: in.BaseBranch, Branch: BranchName, Message: "Set up Bossanova", Files: files})
	if err != nil {
		return Result{}, err
	}
	skipped := make(map[string]bool, len(committed.Skipped))
	for _, name := range committed.Skipped {
		skipped[name] = true
		result.Warnings = append(result.Warnings, name+" is ignored by git and was omitted")
	}
	for _, file := range files {
		if !skipped[file.Path] {
			result.FilePaths = append(result.FilePaths, file.Path)
		}
	}
	if !committed.IsChanged {
		result.Outcome = UpToDate
		return result, nil
	}
	pr, err := s.PullRequests.CreateDraftPR(ctx, vcs.CreatePROpts{RepoPath: in.OriginURL, HeadBranch: BranchName, BaseBranch: in.BaseBranch, Title: "Set up Bossanova", Body: Body(result.FilePaths), Draft: false})
	result.Outcome = Created
	if errors.Is(err, vcs.ErrPRAlreadyExists) {
		var prs []vcs.PRSummary
		prs, err = s.PullRequests.ListOpenPRs(ctx, in.OriginURL)
		if err == nil {
			for _, open := range prs {
				if open.HeadBranch == BranchName && open.BaseBranch == in.BaseBranch {
					pr = &vcs.PRInfo{Number: open.Number, URL: vcs.ConstructPRURL(in.OriginURL, open.Number)}
					break
				}
			}
			if pr == nil {
				err = errors.New("existing setup pull request could not be found")
			}
		}
		result.Outcome = Current
		if committed.IsPushed {
			result.Outcome = Updated
		}
	}
	if err != nil {
		return Result{}, err
	}
	if pr == nil {
		return Result{}, errors.New("setup pull request returned no result")
	}
	result.PRURL = pr.URL
	result.PRNumber = pr.Number
	return result, nil
}

func Body(paths []string) string {
	var b strings.Builder
	b.WriteString("Share this repository's Bossanova setup:\n\n")
	for _, name := range paths {
		fmt.Fprintf(&b, "- `%s`\n", name)
	}
	b.WriteString("\nTeammates get this setup when they register the repository and apply `.boss-project.json`. Repository trust is never committed. Cron jobs follow the file's daemon entries, pinned to the exporting daemon; add an entry for another daemon to run them there.\n")
	return b.String()
}
