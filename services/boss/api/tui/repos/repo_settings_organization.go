package repos

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
)

// orgNoticeWrapConsumed is how many columns an organization notice line spends
// before its text starts: the field-row gutter column, the child indent, and the
// gutter's own border plus padding.
const orgNoticeWrapConsumed = ui.FieldRowGutterColumn + repoSettingsChildIndent + 2

// orgNoticeMinWrap is the narrowest text column worth wrapping into. Below it
// the notice is unreadable either way, so leave it unconstrained rather than
// shredding it one word per line.
const orgNoticeMinWrap = 20

// renderOrgNotice renders one organization notice line (the membership refusal
// or an organizations load failure) under the Organization row, wrapped to the
// terminal rather than truncated at its edge.
//
// The refusal is a full sentence naming the organization and what it costs the
// user, so it outruns a 100-column terminal on its own. An unwrapped status line
// that runs off the edge is a status line the user cannot read — the same defect
// BOS-507 fixed on Home, where the fix was likewise to wrap at the content width
// instead of letting the terminal cut the sentence mid-word.
// organizationNotices returns the organization row's diagnostic lines in render
// order.
//
// The refusal and the load error are two different facts -- what a pick could
// not do, and why the state behind it is unknown -- so both are returned rather
// than the first shadowing the second. A refusal is raised by a keystroke, so
// shadowing would delete the user's only diagnostic at exactly the moment they
// went looking for one.
//
// View() and organizationPickerContent() share this one helper. The overlay is
// the screen the user opened in order to act on the field, so it must not be
// the one screen that omits why the list or the mapping is missing: a failed
// ListOrganizations leaves a picker holding nothing but the Personal row, and
// without these lines there is nothing on screen to distinguish that from
// belonging to no organizations.
func (m RepoSettingsModel) organizationNotices() []string {
	var notices []string
	if m.orgRefusal != "" {
		notices = append(notices, m.orgRefusal)
	}
	switch {
	case m.orgLoadErr != nil:
		notices = append(notices, "Could not load organizations: "+ui.RPCErrorMessage(m.orgLoadErr))
	case m.orgMappingErr != nil:
		notices = append(notices, "Could not read this repo's organization: "+ui.RPCErrorMessage(m.orgMappingErr))
	}
	return notices
}

func (m RepoSettingsModel) renderOrgNotice(text string) string {
	style := ui.StyleStatusWarning
	if wrap := m.width - orgNoticeWrapConsumed; wrap >= orgNoticeMinWrap {
		style = style.Width(wrap)
	}
	return ui.RenderIndentedFieldRow(false, repoSettingsChildIndent, style.Render(text)) + "\n"
}

// organizationPickerContent renders the organization picker overlay. It lists
// Personal plus exactly the caller's organizations, marking the one in force.
func (m RepoSettingsModel) organizationPickerContent() string {
	var b strings.Builder
	// The two literal spaces are this file's header idiom, not a stray indent:
	// Padding(0, 2) plus them lands the header at column 4, the column
	// renderFieldRow draws its rows at, matching "  Automations" and
	// "  Integrations" above.
	b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render("  Organization"))
	b.WriteString("\n")
	current := m.orgMapping.GetOrganizationId()
	unknown := m.organizationMappingUnknown()
	for i, c := range m.orgChoices() {
		label := c.label
		if !unknown && c.id == current {
			label += "  (current)"
		}
		b.WriteString(ui.RenderFieldRow(i == m.orgPickerCursor, label))
		b.WriteString("\n")
	}
	for _, notice := range m.organizationNotices() {
		b.WriteString(m.renderOrgNotice(notice))
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] select"}, []string{"[esc] back"}))
	return b.String()
}
