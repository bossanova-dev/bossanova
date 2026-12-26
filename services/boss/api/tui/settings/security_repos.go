package settings

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/repomark"
)

// RepoCloudClient is the local-only reader of registered repo identities.
type RepoCloudClient interface {
	ListRepoCloudControls(context.Context) ([]*pb.RepoCloudControl, error)
	// ListRepos supplies each repository's chosen mark, matched by checkout.
	ListRepos(context.Context) ([]*pb.Repo, error)
}

func (m *SecurityModel) loadRepos() {
	if m.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	repos, err := m.client.ListRepoCloudControls(ctx)
	if err != nil {
		m.err = err
		return
	}
	for _, repo := range repos {
		if repo != nil {
			m.repos = append(m.repos, repo)
		}
	}
	// Without the registered repositories the names are listed unmarked.
	registered, err := m.client.ListRepos(ctx)
	if err != nil {
		return
	}
	m.marked = make(map[string]*pb.Repo, len(registered))
	for _, repo := range registered {
		m.marked[repo.GetLocalPath()] = repo
	}
	sort.SliceStable(m.repos, func(i, j int) bool {
		a, b := m.repos[i], m.repos[j]
		if repoCloudGroup(a) != repoCloudGroup(b) {
			return repoCloudGroup(a) < repoCloudGroup(b)
		}
		return repoName(a) < repoName(b)
	})
}

func repoCloudGroup(repo *pb.RepoCloudControl) string {
	owner, _, _ := strings.Cut(repo.Name, "/")
	if owner == "" {
		owner = "(unknown owner)"
	}
	host := repo.Host
	if host == "" {
		host = "local"
	}
	return host + "/" + owner
}

func repoCloudIdentity(repo *pb.RepoCloudControl) config.RepoIdentity {
	return config.RepoIdentity{Host: repo.Host, ProviderRepoID: repo.ProviderRepoId, IsIDVerified: repo.IsIdVerified, LocalPath: repo.Checkout, Name: repo.Name, Visibility: repo.Visibility}
}

func repoName(repo *pb.RepoCloudControl) string {
	if repo.DisplayName != "" {
		return repo.DisplayName
	}
	return repo.Name
}

// markedRepoName is repo's name behind its mark, where the registered
// repository at its checkout is known.
func (m SecurityModel) markedRepoName(repo *pb.RepoCloudControl) string {
	registered, ok := m.marked[repo.Checkout]
	if !ok {
		return repoName(repo)
	}
	mark := repomark.Resolve(registered.GetOriginUrl(), registered.GetDisplayName(), registered.GetMarkColor(), registered.GetMarkIcon())
	return ui.MarkedName(mark, repoName(repo))
}

func (m SecurityModel) repoChoice(index int) string {
	return config.RepoCloudControlChoice(m.settings, repoCloudIdentity(m.repos[index]))
}

func (m SecurityModel) repoNeedsFixing(index int) bool {
	return config.HasUnverifiedRepoGrant(m.settings, repoCloudIdentity(m.repos[index]))
}

func (m SecurityModel) repoMode(index int) config.CloudControlMode {
	mode, _ := config.ResolveRepoCloudControl(m.settings, repoCloudIdentity(m.repos[index]))
	return mode
}

// hasOwnAccess reports whether the repo departs from this computer's level,
// either by its own setting or by a setting saved for another copy.
func (m SecurityModel) hasOwnAccess(index int) bool {
	return m.repoChoice(index) != ui.CloudAccessInherit || m.repoNeedsFixing(index)
}

// publicRepoTargets lists the public repos View only would narrow.
func (m SecurityModel) publicRepoTargets() []int {
	var targets []int
	for i, repo := range m.repos {
		if config.SuggestReadOnlyRepo(m.settings, repoCloudIdentity(repo)) {
			targets = append(targets, i)
		}
	}
	return targets
}

func (m SecurityModel) ownerTargets(owner string) []int {
	var targets []int
	for i, repo := range m.repos {
		if repoCloudGroup(repo) == owner {
			targets = append(targets, i)
		}
	}
	return targets
}

// sharedChoice is the stored choice every target agrees on, or "" when they differ.
func (m SecurityModel) sharedChoice(targets []int) string {
	choice := m.repoChoice(targets[0])
	for _, index := range targets[1:] {
		if m.repoChoice(index) != choice {
			return ""
		}
	}
	return choice
}

func (m SecurityModel) openRepoPicker(targets []int, back securityState) SecurityModel {
	title := "What can the cloud do with " + repoName(m.repos[targets[0]]) + "?"
	if len(targets) > 1 {
		title = "What can the cloud do with " + repoCloudGroup(m.repos[targets[0]]) + " repos?"
	}
	m.picker = ui.NewCloudAccessPicker(title, m.sharedChoice(targets), config.MachineCloudControl(m.settings))
	m.edit = securityEdit{repos: targets, back: back}
	m.state = securityPickRepo
	return m
}

// machinePickerNote says which repos a change to this computer's level reaches.
func (m SecurityModel) machinePickerNote() string {
	if len(m.repos) == 0 {
		return ""
	}
	var own []string
	for i, repo := range m.repos {
		if m.hasOwnAccess(i) {
			own = append(own, repoName(repo))
		}
	}
	note := fmt.Sprintf("Applies to %s.", plural(len(m.repos)-len(own), "repo", "repos"))
	switch len(own) {
	case 0:
		return note
	case 1:
		return note + " " + own[0] + " keeps its own setting."
	}
	return note + " " + strings.Join(own, ", ") + " keep their own settings."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (m SecurityModel) updateRepos(msg tea.KeyMsg) SecurityModel {
	if len(m.repos) == 0 {
		if msg.String() == "esc" {
			m.state = securityOverview
		}
		return m
	}
	switch msg.String() {
	case "esc":
		m.state = securityOverview
	case "up", "k":
		m.repoCursor = max(0, m.repoCursor-1)
	case "down", "j":
		m.repoCursor = min(len(m.repos)-1, m.repoCursor+1)
	case "enter":
		return m.openRepoPicker([]int{m.repoCursor}, securityRepos)
	case "o":
		return m.openRepoPicker(m.ownerTargets(repoCloudGroup(m.repos[m.repoCursor])), securityRepos)
	case "p":
		if len(m.publicRepoTargets()) > 0 {
			m.edit = securityEdit{repos: m.publicRepoTargets(), mode: string(config.CloudControlReadOnly), back: securityRepos}
			m.state = securityConfirmPublic
		}
	}
	return m
}

func (m SecurityModel) updateConfirmPublic(msg tea.KeyMsg) SecurityModel {
	switch msg.String() {
	case "y", "Y", "enter":
		m = m.save(m.edit, m.edit.mode)
	case "n", "N", "esc":
		m.state = m.edit.back
	}
	return m
}

// setRepoMode binds mode to the repo's current identity. It also drops the
// repo's settings saved for another copy, unless another registered repo owns
// that checkout, so a save always leaves the repo verified.
func (m SecurityModel) setRepoMode(s *config.Settings, index int, mode string) error {
	repo := m.repos[index]
	id := repoCloudIdentity(repo)
	stale := config.UnverifiedRepoGrants(*s, id)
	s.CloudControlRepos = slices.DeleteFunc(slices.Clone(s.CloudControlRepos), func(g config.CloudControlRepoGrant) bool {
		return slices.Contains(stale, g) && !m.registeredCheckout(g.Checkout, index)
	})
	if err := config.SetRepoCloudControl(s, id, mode); err != nil {
		return fmt.Errorf("%s (%s): %w", repoName(repo), repo.Checkout, err)
	}
	return nil
}

func (m SecurityModel) registeredCheckout(checkout string, except int) bool {
	for i, repo := range m.repos {
		if i != except && checkout != "" && filepath.Clean(repo.Checkout) == filepath.Clean(checkout) {
			return true
		}
	}
	return false
}
