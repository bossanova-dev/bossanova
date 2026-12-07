package repos

import (
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	setupTablePadding       = 1
	setupMinimumTableHeight = 2
)

var setupLabels = map[string]string{
	"tracker": "Tracker", "tracker_team": "Tracker team", "command_build": "Build command", "command_test": "Test command", "command_lint": "Lint command", "proof_publisher": "Proof publisher", "setup_script": "Setup command", "serve_script": "Serve command", "stages": "Stages", "merge_strategy": "Merge strategy", "can_auto_merge": "Mark passing PRs ready", "can_auto_merge_dependabot": "Dependabot auto-merge", "can_auto_repair": "Automatic repair", "is_trusted": "Trust repository",
}

func setupSource(s pb.RepoSetupSource) string {
	switch s {
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT:
		return "default"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED:
		return "detected"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG:
		return ".boss-skills.json"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS:
		return "repo settings"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS:
		return "cron jobs"
	default:
		return "unknown"
	}
}
func (m RepoSetupModel) questions() string {
	var b strings.Builder
	for _, c := range m.checks {
		if !c.GetIsAnswerRequired() || c.GetStatus() == pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK || c.GetStatus() == pb.SetupCheckStatus_SETUP_CHECK_STATUS_DECLINED {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("Before you start [pgup/pgdown] scroll\n")
		}
		b.WriteString(c.GetTitle() + ": " + c.GetRecommendation() + "\n")
		fix := c.GetFix()
		if c.GetId() == "repo-trusted" {
			b.WriteString("[t] trust repository\n")
		} else if fix.GetCommand() != "" {
			b.WriteString(fix.GetCommand() + "\n")
		} else if fix.GetAgentTask() != "" {
			b.WriteString(fix.GetAgentTask() + "\n")
		}
	}
	return b.String()
}
func (m RepoSetupModel) policyLine() string {
	if m.repo.GetCanAutoMerge() {
		return "Passing PRs are marked ready for review automatically; merging follows your merge policy. [m] merge policy"
	}
	return "Passing PRs wait for you to mark them ready; merging follows your merge policy. [m] merge policy"
}
func (m RepoSetupModel) readOnlyHint() string {
	if !m.focused {
		return ""
	}
	i := m.table.Cursor()
	if i < 0 || i >= len(m.fields) {
		return ""
	}
	f := m.fields[i]
	if f.GetKey() == "stages" {
		return "change in Settings → Cron jobs"
	}
	switch f.GetSource() {
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG:
		return "set in .boss-skills.json · boss init"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT, pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED:
		return "detected or default value · boss init"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS:
		return "change in Settings → Cron jobs"
	default:
		return ""
	}
}
func (m RepoSetupModel) wrap(s string) string {
	return lipgloss.NewStyle().Width(max(1, m.width)).Render(s)
}
func (m RepoSetupModel) fixedOverhead() int {
	overhead := 7 + ui.BannerOverhead
	if m.setupPRStatus != "" {
		overhead += lipgloss.Height(m.wrap(m.setupPRStatus)) + 1
	}
	if m.saving {
		overhead++
	}
	if m.err != nil {
		overhead += lipgloss.Height(ui.RenderError(ui.RPCErrorMessage(m.err), m.width)) + 1
	}
	return lipgloss.Height(m.wrap(m.policyLine())) + lipgloss.Height(m.wrap(m.readOnlyHint())) + overhead
}
func (m RepoSetupModel) questionLines() []string {
	questions := strings.TrimSuffix(m.questions(), "\n")
	if questions == "" {
		return nil
	}
	return strings.Split(m.wrap(questions), "\n")
}
func (m RepoSetupModel) questionBodyHeight() int {
	return min(max(0, len(m.questionLines())-1), max(1, m.height-m.fixedOverhead()-setupMinimumTableHeight-1))
}
func (m *RepoSetupModel) scrollQuestions(direction int) {
	height := m.questionBodyHeight()
	m.questionOffset = max(0, min(m.questionOffset+direction*max(1, height-1), len(m.questionLines())-1-height))
}
func (m RepoSetupModel) questionsView() string {
	lines := m.questionLines()
	if len(lines) == 0 {
		return ""
	}
	height := m.questionBodyHeight()
	offset := max(0, min(m.questionOffset, len(lines)-1-height))
	return strings.Join(append([]string{lines[0]}, lines[1+offset:1+offset+height]...), "\n")
}
func (m RepoSetupModel) overhead() int {
	return m.fixedOverhead() + lipgloss.Height(m.questionsView())
}
func (m *RepoSetupModel) buildTable() {
	cursorColumn := ui.CursorColumn
	if !m.focused {
		cursorColumn.Title = ""
	}
	cols := []ui.ResponsiveColumn{
		{Col: cursorColumn, Priority: 0, MinWidth: 1},
		{Col: table.Column{Title: "Setting", Width: 25}, Priority: 0, MinWidth: 10},
		{Col: table.Column{Title: "Value", Width: 26}, Priority: 1, MinWidth: 8},
		{Col: table.Column{Title: "Source", Width: 18}, Priority: 1, MinWidth: 8},
	}
	fitted := ui.FitColumnsIndexed(cols, ui.FitAvailWidth(m.width, setupTablePadding))
	cursor := m.table.Cursor()
	rows := make([]table.Row, len(m.fields))
	for i, f := range m.fields {
		label := setupLabels[f.GetKey()]
		if label == "" {
			label = f.GetKey()
		}
		value := f.GetValue()
		if f.GetKey() == "merge_strategy" {
			value = mergeStrategyLabel(value)
		}
		if f.GetErrorMessage() != "" {
			value = ui.StyleError.Render(f.GetErrorMessage())
		}
		indicator := ""
		if m.focused && i == cursor {
			indicator = ui.CursorChevron
		}
		rows[i] = ui.ProjectRow(fitted, table.Row{indicator, label, value, setupSource(f.GetSource())})
	}
	fittedCols := ui.FittedColumns(fitted)
	ui.SetTableContent(&m.table, fittedCols, rows)
	m.table.SetWidth(ui.ColumnsWidth(fittedCols))
	m.table.SetHeight(max(setupMinimumTableHeight, min(len(rows)+1, m.height-m.overhead())))
	m.table.SetCursor(cursor)
}
func (m RepoSetupModel) View() tea.View {
	if m.setupPRConfirm.Active {
		return tea.NewView(ui.StyleTitle.Render("Set up Bossanova PR") + "\n\n" + m.setupPRConfirm.Footer(m.width))
	}
	if m.trustConfirm {
		return tea.NewView(ui.StyleTitle.Render("Trust this repository?") + "\n\n" + m.wrap(repoTrustExplanation) + "\n" + ui.StyleActionBar.Render("[y/enter] confirm  [n/esc] cancel"))
	}
	if m.editing != "" {
		return tea.NewView(ui.StyleTitle.Render(setupLabels[m.editing]) + "\n\n" + m.input.View() + "\n" + ui.StyleActionBar.Render("[enter] save  [esc] cancel"))
	}
	if !m.loaded {
		return tea.NewView("Loading repository setup…")
	}
	if m.err != nil && !m.hasProjection {
		return tea.NewView(ui.RenderError(ui.RPCErrorMessage(m.err), m.width) + "\n" + ui.StyleActionBar.Render("[enter] continue  [esc] skip"))
	}
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Repository setup: "+m.repo.GetDisplayName()) + "\n\n")
	questions := m.questionsView()
	if len(questions) > 0 {
		b.WriteString(questions)
		b.WriteString("\n")
	}
	b.WriteString(lipgloss.NewStyle().Padding(0, setupTablePadding).Render(m.table.View()) + "\n")
	if m.err != nil {
		b.WriteString(ui.RenderError(ui.RPCErrorMessage(m.err), m.width) + "\n")
	}
	if m.setupPRStatus != "" {
		b.WriteString(m.wrap(m.setupPRStatus) + "\n")
	}
	b.WriteString(m.wrap(m.readOnlyHint()) + "\n")
	b.WriteString(m.wrap(m.policyLine()) + "\n")
	if m.saving {
		b.WriteString("Saving…\n")
	}
	action := ui.StyleSelected.Render("[enter] looks good")
	if !m.checksLoaded {
		action = "Loading setup questions…"
	}
	if m.focused {
		action = "[enter] edit  [tab] looks good"
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{action, "[p] set up Bossanova PR", "[m] merge policy", "[esc] skip"}))
	return tea.NewView(b.String())
}
