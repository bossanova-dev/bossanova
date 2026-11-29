package repos

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type repoLister interface {
	ListRepos(context.Context) ([]*pb.Repo, error)
}

type committedConfigPreviewMsg struct {
	preview CommittedConfigPreview
	err     error
}

type committedConfigAppliedMsg struct {
	summary       string
	err           error
	repo          *pb.Repo
	refreshFailed bool
}

// SetCommittedConfigApplier installs the local committed .boss-project.json
// applier run after repository registration. Leave nil when driving a remote
// or SSH-host daemon.
func (m *RepoAddModel) SetCommittedConfigApplier(a CommittedConfigApplier) {
	m.committedConfig = a
}

func (m RepoAddModel) projectConfigActive() bool {
	return m.projectConfigBusy != "" || m.projectConfigErr != nil || m.phase == repoAddPhaseProjectConfig
}

func (m RepoAddModel) spinnerActive() bool {
	return m.phase == repoAddPhaseGitHubApp || m.cloning || m.projectConfigBusy != ""
}

func (m RepoAddModel) handleRepoCreated(repo *pb.Repo, err, configErr error) (RepoAddModel, tea.Cmd) {
	if err != nil {
		m.err = err
		return m, nil
	}
	m.createdRepo = repo
	return m.startCommittedConfig(configErr)
}

func (m RepoAddModel) startCommittedConfig(configErr error) (RepoAddModel, tea.Cmd) {
	if m.committedConfig == nil {
		return m.afterRepoCreated(configErr)
	}
	m.heldConfigErr = configErr
	m.projectConfigBusy = "Reading .boss-project.json…"
	m.projectConfigPreview = CommittedConfigPreview{}
	m.projectConfigScroll = 0
	m.projectConfigErr = nil
	return m, tea.Batch(m.spinner.Tick, m.previewCommittedConfigCmd())
}

func (m RepoAddModel) previewCommittedConfigCmd() tea.Cmd {
	applier := m.committedConfig
	ctx := m.ctx
	repo := m.createdRepo
	return func() tea.Msg {
		preview, err := applier.PreviewCommitted(ctx, repo)
		return committedConfigPreviewMsg{preview: preview, err: err}
	}
}

func (m RepoAddModel) applyCommittedConfigCmd(confirmed bool) tea.Cmd {
	applier := m.committedConfig
	client := m.client
	ctx := m.ctx
	repo := m.createdRepo
	shown := m.projectConfigPreview
	return func() tea.Msg {
		summary, err := applier.ApplyCommitted(ctx, repo, shown, confirmed)
		if err != nil {
			return committedConfigAppliedMsg{summary: summary, err: err}
		}
		refreshed, ok, supported := refreshCreatedRepo(ctx, client, repo)
		if supported && !ok {
			return committedConfigAppliedMsg{summary: summary, refreshFailed: true}
		}
		return committedConfigAppliedMsg{summary: summary, repo: refreshed}
	}
}

func refreshCreatedRepo(ctx context.Context, client AddClient, current *pb.Repo) (*pb.Repo, bool, bool) {
	lister, ok := client.(repoLister)
	if !ok || current == nil || current.GetId() == "" {
		return current, true, false
	}
	list, err := lister.ListRepos(ctx)
	if err != nil {
		return nil, false, true
	}
	for _, r := range list {
		if r != nil && r.GetId() == current.GetId() {
			return r, true, true
		}
	}
	return nil, false, true
}

func (m RepoAddModel) handleCommittedConfigPreview(msg committedConfigPreviewMsg) (RepoAddModel, tea.Cmd) {
	m.projectConfigBusy = ""
	if msg.err != nil {
		m.projectConfigErr = msg.err
		return m, nil
	}
	if !msg.preview.Found || !msg.preview.HasWrites {
		return m.finishCommittedConfig()
	}
	m.projectConfigPreview = msg.preview
	m.projectConfigScroll = 0
	if !msg.preview.NeedsConfirmation {
		m.projectConfigBusy = "Applying .boss-project.json…"
		return m, tea.Batch(m.spinner.Tick, m.applyCommittedConfigCmd(false))
	}
	m.phase = repoAddPhaseProjectConfig
	return m, nil
}

func (m RepoAddModel) handleCommittedConfigApplied(msg committedConfigAppliedMsg) (RepoAddModel, tea.Cmd) {
	m.projectConfigBusy = ""
	if msg.err != nil {
		m.linearLabels.asked = true
		m.projectConfigErr = msg.err
		return m, nil
	}
	if msg.refreshFailed {
		m.linearLabels.asked = true
	} else if msg.repo != nil {
		m.createdRepo = msg.repo
	}
	return m.finishCommittedConfig()
}

func (m RepoAddModel) updateProjectConfigKey(msg tea.KeyMsg) (RepoAddModel, tea.Cmd) {
	if m.projectConfigBusy != "" {
		return m, nil
	}
	if m.projectConfigErr != nil {
		if msg.String() == "esc" {
			return m.finishCommittedConfig()
		}
		return m, nil
	}
	switch msg.String() {
	case "enter":
		m.projectConfigBusy = "Applying .boss-project.json…"
		return m, tea.Batch(m.spinner.Tick, m.applyCommittedConfigCmd(true))
	case "esc":
		m.projectConfigBusy = "Applying .boss-project.json…"
		return m, tea.Batch(m.spinner.Tick, m.applyCommittedConfigCmd(false))
	case "down", "j":
		m.scrollProjectConfig(1)
	case "up", "k":
		m.scrollProjectConfig(-1)
	case "pgdown", "f", "ctrl+d", "space", " ":
		m.scrollProjectConfigPage(1)
	case "pgup", "b", "ctrl+u":
		m.scrollProjectConfigPage(-1)
	case "home", "g":
		m.projectConfigScroll = 0
	case "end", "G":
		m.projectConfigScroll = m.projectConfigMaxScroll()
	}
	return m, nil
}

func (m RepoAddModel) finishCommittedConfig() (RepoAddModel, tea.Cmd) {
	cfgErr := m.heldConfigErr
	m.heldConfigErr = nil
	m.projectConfigBusy = ""
	m.projectConfigErr = nil
	m.projectConfigPreview = CommittedConfigPreview{}
	m.projectConfigScroll = 0
	if m.phase == repoAddPhaseProjectConfig {
		m.phase = repoAddPhaseDetails
	}
	return m.afterRepoCreated(cfgErr)
}

type projectConfigLayout struct {
	header     string
	lines      []string
	visible    int
	scrollable bool
	bar        string
}

func (m RepoAddModel) projectConfigLayout() projectConfigLayout {
	padding := lipgloss.NewStyle().Padding(0, 2)
	if m.width > 4 {
		padding = padding.Width(m.width)
	}
	var hdr strings.Builder
	hdr.WriteString(ui.StyleTitle.Render("Apply committed .boss-project.json"))
	hdr.WriteString("\n\n")
	if m.projectConfigPreview.Source != "" {
		hdr.WriteString(padding.Render(ui.StyleSubtle.Render(m.projectConfigPreview.Source)))
		hdr.WriteString("\n\n")
	}
	header := hdr.String()

	var lines []string
	if planText := strings.TrimRight(m.projectConfigPreview.Text, "\n"); planText != "" {
		lines = strings.Split(padding.Render(planText), "\n")
	}

	bar := ui.ActionBarWidth(m.width, []string{"[enter] apply all"}, []string{"[esc] skip marked changes"})
	if m.height <= 0 || len(lines) == 0 {
		return projectConfigLayout{header: header, lines: lines, visible: len(lines), bar: bar}
	}

	headerLines := strings.Count(header, "\n")
	barLines := strings.Count(bar, "\n") + 1
	avail := m.height - ui.BannerOverhead - headerLines - barLines
	if len(lines) <= avail {
		return projectConfigLayout{header: header, lines: lines, visible: len(lines), bar: bar}
	}

	scrollBar := ui.ActionBarWidth(
		m.width,
		[]string{"[enter] apply all"},
		[]string{"[↑/↓] scroll", "[esc] skip marked changes"},
	)
	scrollBarLines := strings.Count(scrollBar, "\n") + 1
	visible := max(m.height-ui.BannerOverhead-headerLines-scrollBarLines-1, 1)
	if len(lines) <= visible {
		return projectConfigLayout{header: header, lines: lines, visible: len(lines), bar: bar}
	}
	return projectConfigLayout{
		header:     header,
		lines:      lines,
		visible:    visible,
		scrollable: true,
		bar:        scrollBar,
	}
}

func (m *RepoAddModel) scrollProjectConfig(delta int) {
	maxOffset := m.projectConfigMaxScroll()
	m.projectConfigScroll = min(max(m.projectConfigScroll+delta, 0), maxOffset)
}

func (m *RepoAddModel) scrollProjectConfigPage(dir int) {
	layout := m.projectConfigLayout()
	step := max(layout.visible-1, 1)
	maxOffset := max(len(layout.lines)-layout.visible, 0)
	m.projectConfigScroll = min(max(m.projectConfigScroll+dir*step, 0), maxOffset)
}

func (m RepoAddModel) projectConfigMaxScroll() int {
	layout := m.projectConfigLayout()
	return max(len(layout.lines)-layout.visible, 0)
}

func (m RepoAddModel) projectConfigView() string {
	if m.projectConfigBusy != "" {
		return lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorInfo).Render(
			m.spinner.View() + m.projectConfigBusy,
		)
	}
	if m.projectConfigErr != nil {
		name := ""
		if m.createdRepo != nil {
			name = m.createdRepo.DisplayName
		}
		body := fmt.Sprintf(
			"Repository %q was added, but applying .boss-project.json failed:\n\n  %v\n\nRun `boss project apply` in the checkout.",
			name, m.projectConfigErr,
		)
		return lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorWarning).Render(body) + "\n" +
			ui.ActionBarWidth(m.width, []string{"[esc] continue"})
	}

	layout := m.projectConfigLayout()
	var b strings.Builder
	b.WriteString(layout.header)
	if len(layout.lines) > 0 {
		offset := min(max(m.projectConfigScroll, 0), max(len(layout.lines)-layout.visible, 0))
		end := min(offset+layout.visible, len(layout.lines))
		b.WriteString(strings.Join(layout.lines[offset:end], "\n"))
		b.WriteString("\n")
		if layout.scrollable {
			status := fmt.Sprintf("Showing lines %d-%d of %d", offset+1, end, len(layout.lines))
			b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(ui.StyleSubtle.Render(status)))
			b.WriteString("\n")
		}
	}
	b.WriteString(layout.bar)
	return b.String()
}
