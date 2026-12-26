package repos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const linearLabelsFixCommand = "boss init --merge --create-labels"

// SeveralLinearTeamsClass is the error class of a label check on a checkout that
// lists several Linear teams. Labels are created for a single team only, so the
// command above is no help there.
const SeveralLinearTeamsClass = "this repository lists several Linear teams"

type linearLabelsStep int

const (
	linearLabelsStepChecking linearLabelsStep = iota
	linearLabelsStepAsking
	linearLabelsStepCreating
	linearLabelsStepResult
	linearLabelsStepNotice
)

type repoAddLinearLabels struct {
	step     linearLabelsStep
	gap      LinearLabelGap
	result   LinearLabelResult
	errClass string
	attempt  int
	asked    bool
	cancel   context.CancelFunc
}

type linearLabelsCheckedMsg struct {
	gap     LinearLabelGap
	err     error
	attempt int
}

type linearLabelsCreatedMsg struct {
	result  LinearLabelResult
	attempt int
}

func (m *RepoAddModel) cancelLinearLabelsOp() {
	if m.linearLabels.cancel != nil {
		m.linearLabels.cancel()
		m.linearLabels.cancel = nil
	}
}

func (m *RepoAddModel) beginLinearLabelsCtx() context.Context {
	m.cancelLinearLabelsOp()
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	m.linearLabels.cancel = cancel
	return ctx
}

func (m RepoAddModel) startLinearLabels() (RepoAddModel, tea.Cmd) {
	m.phase = repoAddPhaseLinearLabels
	m.linearLabels.attempt++
	m.linearLabels.asked = true
	m.linearLabels.step = linearLabelsStepChecking
	m.linearLabels.gap = LinearLabelGap{}
	m.linearLabels.result = LinearLabelResult{}
	m.linearLabels.errClass = ""
	ctx := m.beginLinearLabelsCtx()
	return m, tea.Batch(m.spinner.Tick, m.checkLinearLabelsCmd(m.linearLabels.attempt, ctx))
}

func (m RepoAddModel) finishAfterLinearLabels() RepoAddModel {
	if m.shouldOfferGitHubAppInstall() {
		return m.promptGitHubAppInstall()
	}
	m.phase = repoAddPhaseDone
	m.done = true
	return m
}

func (m RepoAddModel) leaveLinearLabels() RepoAddModel {
	m.cancelLinearLabelsOp()
	m.linearLabels.attempt++
	m.linearLabels.asked = true
	return m.finishAfterLinearLabels()
}

func (m RepoAddModel) checkLinearLabelsCmd(attempt int, ctx context.Context) tea.Cmd {
	client := m.linearLabelClient
	repo := m.createdRepo
	return func() tea.Msg {
		gap, err := client.CheckLinearLabels(ctx, repo)
		return linearLabelsCheckedMsg{gap: gap, err: err, attempt: attempt}
	}
}

func (m RepoAddModel) createLinearLabelsCmd(attempt int, ctx context.Context, gap LinearLabelGap) tea.Cmd {
	client := m.linearLabelClient
	repo := m.createdRepo
	return func() tea.Msg {
		res := client.CreateLinearLabels(ctx, repo, gap)
		return linearLabelsCreatedMsg{result: res, attempt: attempt}
	}
}

func (m RepoAddModel) updateLinearLabels(msg tea.Msg) (RepoAddModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.linearLabels.step == linearLabelsStepChecking || m.linearLabels.step == linearLabelsStepCreating {
			return m, cmd
		}
		return m, nil

	case linearLabelsCheckedMsg:
		if msg.attempt != m.linearLabels.attempt || m.linearLabels.step != linearLabelsStepChecking {
			return m, nil
		}
		m.cancelLinearLabelsOp()
		if msg.err != nil {
			m.linearLabels.step = linearLabelsStepNotice
			m.linearLabels.errClass = linearLabelErrorClass(msg.err, m.createdRepo)
			return m, nil
		}
		if len(msg.gap.Missing) == 0 {
			return m.leaveLinearLabels(), nil
		}
		for _, name := range msg.gap.Missing {
			if !isSafeLinearLabelName(name) {
				m.linearLabels.step = linearLabelsStepNotice
				m.linearLabels.errClass = "invalid label name"
				return m, nil
			}
		}
		m.linearLabels.step = linearLabelsStepAsking
		m.linearLabels.gap = msg.gap
		return m, nil

	case linearLabelsCreatedMsg:
		if msg.attempt != m.linearLabels.attempt || m.linearLabels.step != linearLabelsStepCreating {
			return m, nil
		}
		m.cancelLinearLabelsOp()
		m.linearLabels.step = linearLabelsStepResult
		m.linearLabels.result = msg.result
		return m, nil

	case tea.KeyMsg:
		return m.updateLinearLabelsKey(msg)
	}
	return m, nil
}

func (m RepoAddModel) updateLinearLabelsKey(msg tea.KeyMsg) (RepoAddModel, tea.Cmd) {
	key := msg.String()
	switch m.linearLabels.step {
	case linearLabelsStepChecking, linearLabelsStepCreating:
		if key == "esc" || key == "ctrl+x" {
			return m.leaveLinearLabels(), nil
		}
	case linearLabelsStepAsking:
		switch key {
		case "enter":
			m.linearLabels.step = linearLabelsStepCreating
			m.linearLabels.attempt++
			ctx := m.beginLinearLabelsCtx()
			return m, tea.Batch(m.spinner.Tick, m.createLinearLabelsCmd(m.linearLabels.attempt, ctx, m.linearLabels.gap))
		case "esc", "ctrl+x":
			return m.leaveLinearLabels(), nil
		}
	case linearLabelsStepResult, linearLabelsStepNotice:
		switch key {
		case "enter", "esc", "ctrl+x":
			return m.leaveLinearLabels(), nil
		}
	}
	return m, nil
}

func (m RepoAddModel) linearLabelsView() string {
	padding := lipgloss.NewStyle().Padding(0, 2)
	switch m.linearLabels.step {
	case linearLabelsStepChecking:
		body := m.spinner.View() + "Checking Linear pipeline labels…"
		return padding.Foreground(ui.ColorInfo).Render(body) + "\n" +
			ui.StyleActionBar.Render("[esc] skip")

	case linearLabelsStepAsking:
		gap := m.linearLabels.gap
		workspace := sanitizeLinearDisplay(gap.Workspace)
		team := sanitizeLinearDisplay(gap.Team)
		target := fmt.Sprintf("workspace %q, team %s", workspace, team)
		if workspace == "" {
			target = fmt.Sprintf("team %s", team)
		}
		body := fmt.Sprintf("Create the missing Linear labels %s in %s?\n\n", strings.Join(gap.Missing, ", "), target) +
			"The Bossanova pipeline uses them to pick up and route work, and a Linear team is shared, so nothing is created without a yes.\n\n" +
			"You can create them later with: " + linearLabelsFixCommand
		return padding.Render(body) + "\n" +
			ui.StyleActionBar.Render("[enter] create  [esc] skip")

	case linearLabelsStepCreating:
		body := m.spinner.View() + "Creating Linear pipeline labels…"
		return padding.Foreground(ui.ColorInfo).Render(body) + "\n" +
			ui.StyleActionBar.Render("[esc] cancel")

	case linearLabelsStepResult:
		var lines []string
		for _, name := range m.linearLabels.result.Created {
			lines = append(lines, "created "+formatLinearLabelResultName(name))
		}
		for _, f := range m.linearLabels.result.Failed {
			lines = append(lines, fmt.Sprintf("could not create %s (%s)", formatLinearLabelResultName(f.Name), sanitizeLinearDisplay(redactLinearKey(f.Class, m.createdRepo))))
		}
		if len(m.linearLabels.result.Failed) > 0 {
			lines = append(lines, "", "You can create them later with: "+linearLabelsFixCommand)
		}
		style := padding.Foreground(ui.ColorSuccess)
		if len(m.linearLabels.result.Failed) > 0 {
			style = padding.Foreground(ui.ColorWarning)
		}
		return style.Render(strings.Join(lines, "\n")) + "\n" +
			ui.StyleActionBar.Render("[enter/esc] continue")

	case linearLabelsStepNotice:
		next := "You can create them later with: " + linearLabelsFixCommand
		if m.linearLabels.errClass == SeveralLinearTeamsClass {
			next = "See which labels each team is missing with: boss init check"
		}
		body := fmt.Sprintf("Could not check Linear pipeline labels (%s).\n\n%s", sanitizeLinearDisplay(m.linearLabels.errClass), next)
		return padding.Foreground(ui.ColorWarning).Render(body) + "\n" +
			ui.StyleActionBar.Render("[esc] continue")
	}
	return ""
}

func isSafeLinearLabelName(s string) bool {
	return strings.TrimSpace(s) != "" && sanitizeLinearDisplay(s) == s
}

func formatLinearLabelResultName(name string) string {
	clean := sanitizeLinearDisplay(name)
	if clean == "" {
		return "[invalid label name]"
	}
	return clean
}

func sanitizeLinearDisplay(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
}

func linearLabelErrorClass(err error, repo *pb.Repo) string {
	if err == nil {
		return ""
	}
	var classed interface{ Class() string }
	if errors.As(err, &classed) && classed.Class() != "" {
		return redactLinearKey(classed.Class(), repo)
	}
	return redactLinearKey(err.Error(), repo)
}

func redactLinearKey(s string, repo *pb.Repo) string {
	if key := repo.GetLinearApiKey(); key != "" {
		return strings.ReplaceAll(s, key, "[redacted]")
	}
	return s
}
