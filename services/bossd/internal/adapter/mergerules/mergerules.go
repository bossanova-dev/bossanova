// Package mergerules reads what a repository's merge rules did, and which rule
// the person's own merges suggest, with the script of the installed boss-verify
// skill: the same code that decides what merges.
package mergerules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/skilltool"
	"github.com/recurser/bossd/internal/domain"
)

// The script asks GitHub for hundreds of pull requests, page by page.
const timeout = 4 * time.Minute

// configFile is where a repository keeps its rules.
const configFile = ".boss-skills.json"

// ErrNoRules means that this repository's rules cannot be read here.
var ErrNoRules = errors.New("merge rules cannot be read for this repository")

// Reader runs the script in a repository's checkout.
type Reader struct {
	Options func(repo *models.Repo, command string) gatecmd.Options
	// Script is found among the installed skills when empty.
	Script string
}

func (r *Reader) tool() *skilltool.Runner {
	return &skilltool.Runner{Options: r.Options, Script: r.Script, Timeout: timeout, Name: filepath.Join("boss-verify", "toolbox", "verify", "verify-merge-rules.mjs")}
}

type wireRule struct {
	Name  string   `json:"name,omitempty"`
	Level string   `json:"level,omitempty"`
	Area  string   `json:"area,omitempty"`
	Paths []string `json:"paths,omitempty"`
	Since string   `json:"since,omitempty"`
}

type wireReport struct {
	State string `json:"state"`
	Why   string `json:"why"`
	Rules []struct {
		Rule   json.RawMessage `json:"rule"`
		Merged *int            `json:"merged"`
		Paused *struct {
			At       time.Time `json:"at"`
			Reverted int       `json:"reverted"`
		} `json:"paused"`
	} `json:"rules"`
	AlwaysReview []string `json:"alwaysReview"`
	Suggestion   *struct {
		Rule  wireRule `json:"rule"`
		Pulls []struct {
			Number int       `json:"number"`
			Title  string    `json:"title"`
			URL    string    `json:"url"`
			At     time.Time `json:"at"`
		} `json:"pulls"`
	} `json:"suggestion"`
}

// Read returns the repository's rules on its base branch, without suggesting
// one for a dismissed path.
func (r *Reader) Read(ctx context.Context, repo *models.Repo, dismissed []string, replies []domain.PRReply) (domain.MergeRulesReport, error) {
	slug := vcs.RepoSlug(repo.OriginURL)
	if slug == "" {
		return domain.MergeRulesReport{}, ErrNoRules
	}
	args := []string{"report", "--repo", slug, "--base", repo.DefaultBaseBranch}
	for _, path := range dismissed {
		args = append(args, "--dismissed", path)
	}
	if len(replies) > 0 {
		words := make([]string, len(replies))
		for i, reply := range replies {
			words[i] = strconv.Itoa(reply.Number) + "@" + reply.At.UTC().Format(time.RFC3339)
		}
		args = append(args, "--replied", strings.Join(words, ","))
	}
	out, err := r.tool().Run(ctx, repo, args...)
	if errors.Is(err, skilltool.ErrNotInstalled) {
		return domain.MergeRulesReport{}, ErrNoRules
	}
	if err != nil {
		return domain.MergeRulesReport{}, err
	}
	return parse(out)
}

func parse(out []byte) (domain.MergeRulesReport, error) {
	var wire wireReport
	if err := json.Unmarshal(out, &wire); err != nil {
		return domain.MergeRulesReport{}, fmt.Errorf("read the merge rules: %w", err)
	}
	if wire.State != "ok" {
		return domain.MergeRulesReport{}, fmt.Errorf("the merge rules are %s: %s", wire.State, wire.Why)
	}
	report := domain.MergeRulesReport{AlwaysAsk: wire.AlwaysReview}
	for _, one := range wire.Rules {
		var rule wireRule
		if err := json.Unmarshal(one.Rule, &rule); err != nil {
			return domain.MergeRulesReport{}, fmt.Errorf("read a merge rule: %w", err)
		}
		sum := sha256.Sum256(one.Rule)
		read := domain.MergeRule{
			ID: hex.EncodeToString(sum[:6]), Source: string(one.Rule),
			Name: rule.Name, Level: rule.Level, Area: rule.Area, Paths: rule.Paths, Since: rule.Since, Merged: one.Merged,
		}
		if one.Paused != nil {
			read.PausedAt, read.RevertedPR = &one.Paused.At, one.Paused.Reverted
		}
		report.Rules = append(report.Rules, read)
	}
	if found := wire.Suggestion; found != nil && len(found.Rule.Paths) == 1 {
		report.Suggestion = &domain.MergeRuleSuggestion{Name: found.Rule.Name, Level: found.Rule.Level, Path: found.Rule.Paths[0]}
		for _, pull := range found.Pulls {
			report.Suggestion.Merged = append(report.Suggestion.Merged, domain.MergedPR{Number: pull.Number, Title: pull.Title, URL: pull.URL, MergedAt: pull.At})
		}
	}
	return report, nil
}

// AddCommand is the shell command that adds the suggested rule, counting from day.
func (r *Reader) AddCommand(suggestion domain.MergeRuleSuggestion, day string) (string, error) {
	return r.edit(map[string]any{"add": wireRule{Name: suggestion.Name, Level: suggestion.Level, Paths: []string{suggestion.Path}, Since: day}})
}

// RemoveCommand is the shell command that takes the rule out.
func (r *Reader) RemoveCommand(rule domain.MergeRule) (string, error) {
	return r.edit(map[string]any{"remove": json.RawMessage(rule.Source)})
}

// ResumeCommand is the shell command that has the rule count from day again.
func (r *Reader) ResumeCommand(rule domain.MergeRule, day string) (string, error) {
	return r.edit(map[string]any{"resume": json.RawMessage(rule.Source), "since": day})
}

// AlwaysAskCommand is the shell command that replaces the paths a person always reviews.
func (r *Reader) AlwaysAskCommand(paths []string) (string, error) {
	return r.edit(map[string]any{"alwaysReview": append([]string{}, paths...)})
}

func (r *Reader) edit(change map[string]any) (string, error) {
	script, err := r.tool().Path()
	if err != nil {
		return "", ErrNoRules
	}
	var text strings.Builder
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(change); err != nil {
		return "", fmt.Errorf("write the change to the merge rules: %w", err)
	}
	return skilltool.Command(script, "edit", "--file", configFile, "--change", strings.TrimSpace(text.String())), nil
}
