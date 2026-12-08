// Package setuppr collects portable repository setup and publishes its pull request.
package setuppr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/domain/keyedgate"
)

const BranchName = "bossanova/setup"

const MaxIncludeBytes = 1 << 20

var ErrPrecondition = errors.New("setup precondition")

const skillsFile = ".boss-skills.json"

var configPaths = map[string]bool{projectconfig.FileName: true, skillsFile: true}

type File struct {
	Path    string
	Content []byte
	// IsExecutable commits the file as 100755, so setup and serve scripts stay runnable.
	IsExecutable bool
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
			return ChangeSet{{Path: projectconfig.FileName, Content: project}}, nil, nil
		},
		func(context.Context) (ChangeSet, []string, error) {
			root, err := os.OpenRoot(repoPath)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: open checkout: %v", ErrPrecondition, err)
			}
			defer func() { _ = root.Close() }()
			data, err := root.ReadFile(skillsFile)
			if errors.Is(err, os.ErrNotExist) {
				return nil, []string{skillsFile + " is absent; skills continue to resolve by detection"}, nil
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%w: read %s: %v", ErrPrecondition, skillsFile, err)
			}
			var object map[string]json.RawMessage
			if err = json.Unmarshal(data, &object); err != nil || object == nil {
				return nil, nil, fmt.Errorf("%w: %s must contain a JSON object", ErrPrecondition, skillsFile)
			}
			return ChangeSet{{Path: skillsFile, Content: data}}, nil, nil
		},
	}
}

func IncludeSource(repoPath string, paths []string) Source {
	return func(context.Context) (ChangeSet, []string, error) {
		if len(paths) == 0 {
			return nil, nil, nil
		}
		seen := make(map[string]bool, len(paths))
		for _, name := range paths {
			if err := validateIncludePath(name); err != nil {
				return nil, nil, err
			}
			if seen[name] {
				return nil, nil, fmt.Errorf("%w: include path %q is named twice", ErrPrecondition, name)
			}
			seen[name] = true
		}
		root, err := os.OpenRoot(repoPath)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: open checkout: %v", ErrPrecondition, err)
		}
		defer func() { _ = root.Close() }()
		files := make(ChangeSet, 0, len(paths))
		for _, name := range paths {
			file, err := readInclude(root, name)
			if err != nil {
				return nil, nil, err
			}
			files = append(files, file)
		}
		return files, nil, nil
	}
}

func validateIncludePath(name string) error {
	slashed := filepath.ToSlash(name)
	switch {
	case name == "":
		return fmt.Errorf("%w: include path is empty", ErrPrecondition)
	case !filepath.IsLocal(name) || filepath.Clean(name) != name:
		return fmt.Errorf("%w: include path %q must be a clean path inside the checkout", ErrPrecondition, name)
	case slashed == ".git" || strings.HasPrefix(slashed, ".git/"):
		return fmt.Errorf("%w: include path %q is inside .git", ErrPrecondition, name)
	case configPaths[slashed]:
		return fmt.Errorf("%w: %s is carried automatically; do not include it", ErrPrecondition, name)
	}
	return nil
}

func readInclude(root *os.Root, name string) (File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return File{}, fmt.Errorf("%w: include %s: %v", ErrPrecondition, name, err)
	}
	if !info.Mode().IsRegular() {
		return File{}, fmt.Errorf("%w: include %s is not a regular file", ErrPrecondition, name)
	}
	if info.Size() > MaxIncludeBytes {
		return File{}, fmt.Errorf("%w: include %s exceeds %d bytes", ErrPrecondition, name, MaxIncludeBytes)
	}
	file, err := root.Open(name)
	if err != nil {
		return File{}, fmt.Errorf("%w: include %s: %v", ErrPrecondition, name, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, MaxIncludeBytes+1))
	if err != nil {
		return File{}, fmt.Errorf("%w: read %s: %v", ErrPrecondition, name, err)
	}
	if len(data) > MaxIncludeBytes {
		return File{}, fmt.Errorf("%w: include %s exceeds %d bytes", ErrPrecondition, name, MaxIncludeBytes)
	}
	return File{Path: name, Content: data, IsExecutable: info.Mode().Perm()&0o111 != 0}, nil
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
	// SetupBranchFiles lists the files the remote branch adds or changes relative to its merge-base
	// with the remote base branch and that still differ from that base, or none when the branch is absent.
	SetupBranchFiles(ctx context.Context, repoPath, baseBranch, branch string) ([]string, error)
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
	// NeedsIncludes pushes nothing: the open setup branch carries files the caller did not name.
	NeedsIncludes
)

type Input struct {
	RepoID, RepoPath, OriginURL, BaseBranch string
	Project                                 []byte
	// IncludePaths names extra checkout files to commit with the config files.
	IncludePaths []string
	Warnings     []string
}
type Result struct {
	Outcome             Outcome
	PRURL               string
	PRNumber            int
	BranchName          string
	FilePaths, Warnings []string
	// CarriedPaths lists, with NeedsIncludes, the setup branch's files the caller must name to keep.
	CarriedPaths []string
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
	unnamed, dropped, err := s.unnamedCarried(ctx, in)
	if err != nil {
		return Result{}, err
	}
	if len(unnamed) > 0 {
		return Result{Outcome: NeedsIncludes, BranchName: BranchName, CarriedPaths: unnamed, Warnings: append(in.Warnings, dropped...)}, nil
	}
	files, warnings, err := Collect(ctx, append(ConfigSources(in.RepoPath, in.Project), IncludeSource(in.RepoPath, in.IncludePaths)))
	if err != nil {
		return Result{}, err
	}
	result := Result{BranchName: BranchName, Warnings: append(append(in.Warnings, dropped...), warnings...)}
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

func (s *Service) unnamedCarried(ctx context.Context, in Input) ([]string, []string, error) {
	carried, err := s.Branch.SetupBranchFiles(ctx, in.RepoPath, in.BaseBranch, BranchName)
	if err != nil || len(carried) == 0 {
		return nil, nil, err
	}
	root, err := os.OpenRoot(in.RepoPath)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open checkout: %v", ErrPrecondition, err)
	}
	defer func() { _ = root.Close() }()
	var unnamed, dropped []string
	for _, name := range carried {
		if configPaths[filepath.ToSlash(name)] || slices.Contains(in.IncludePaths, name) {
			continue
		}
		_, err = root.Lstat(name)
		switch {
		case err == nil:
			unnamed = append(unnamed, name)
		case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			dropped = append(dropped, name+" is no longer in the checkout and drops off the setup pull request")
		default:
			return nil, nil, fmt.Errorf("%w: check carried file %s: %v", ErrPrecondition, name, err)
		}
	}
	slices.Sort(unnamed)
	return unnamed, dropped, nil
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
