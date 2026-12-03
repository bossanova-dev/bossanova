package bugreport

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/report"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog/log"
)

type reportGeneration struct{ _ byte }
type collectedMsg struct {
	generation *reportGeneration
	sections   []report.Section
}

func (m Model) collect() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, bugReportSubmitTimeout)
		defer cancel()
		result := collectedMsg{
			generation: m.generation,
			sections:   []report.Section{{Title: "Context", Err: errors.New("collection failed")}},
		}
		<-safego.Go(log.Logger, func() {
			result.sections = report.CollectSections(ctx, m.client, m.session, m.daemonStatuses)
		})
		return result
	}
}

func (m Model) updateReview(key tea.KeyMsg) (Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.cancel = true
	case "up", "k":
		m.sectionCursor = max(0, m.sectionCursor-1)
		m.refreshPreview()
	case "down", "j":
		m.sectionCursor = min(len(m.sections)-1, m.sectionCursor+1)
		m.refreshPreview()
	case "space", " ":
		if len(m.sections) > 0 && m.sections[m.sectionCursor].Err == nil {
			m.sections[m.sectionCursor].Included = !m.sections[m.sectionCursor].Included
		}
	case "enter":
		m.phase = bugReportPhaseSubmitting
		return m, tea.Batch(m.submit(), m.spinner.Tick)
	case "pgdown", "pgup", "ctrl+d", "ctrl+u", "left", "right":
		var cmd tea.Cmd
		m.preview, cmd = m.preview.Update(key)
		return m, cmd
	}
	return m, nil
}

const defaultReviewWidth = 80
const defaultReviewHeight = 24
const reviewHorizontalPadding = 2
const reviewChromeLines = 9

func (m *Model) resizePreview() {
	m.preview.SetWidth(max(1, m.width-reviewHorizontalPadding*2))
	m.preview.SetHeight(max(1, m.height-ui.BannerOverhead-reviewChromeLines-len(m.sections)))
}

func (m *Model) refreshPreview() {
	m.resizePreview()
	if len(m.sections) == 0 {
		return
	}
	section := m.sections[m.sectionCursor]
	text := section.Text
	if section.Err != nil {
		text = "Unavailable: " + section.Err.Error()
	}
	m.preview.SetContent(text)
	m.preview.GotoTop()
}

func (m Model) reviewView() string {
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Review bug report") + "\n\n")
	for i, section := range m.sections {
		label := fmt.Sprintf("%s (%d bytes)", section.Title, len(section.Text))
		if section.Err != nil {
			label = section.Title + " — unavailable"
		}
		b.WriteString(ui.RenderFieldRow(i == m.sectionCursor, ui.RenderCheckboxLabel(section.Included, ansi.Truncate(label, max(1, m.width-reviewHorizontalPadding*2-4), "…"))) + "\n")
	}
	b.WriteString("\n" + lipgloss.NewStyle().Padding(0, reviewHorizontalPadding).Render(m.preview.View()) + "\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[↑/↓] section", "[space] include", "[pgup/pgdown] scroll", "[enter] submit", "[esc] cancel"}))
	return b.String()
}
