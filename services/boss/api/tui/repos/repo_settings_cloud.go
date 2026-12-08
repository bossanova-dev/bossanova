package repos

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// RepoCloudClient is the optional local-only reader of registered repo
// identities. Without it the Cloud access row is hidden.
type RepoCloudClient interface {
	ListRepoCloudControls(context.Context) ([]*pb.RepoCloudControl, error)
}

// repoCloudAccess is the Cloud access row's state. A nil identity hides the
// row; the picker and the Full access confirmation are its two overlays, and
// confirm is the choice waiting for that confirmation, or "".
type repoCloudAccess struct {
	identity *pb.RepoCloudControl
	settings config.Settings
	picker   ui.CloudAccessPicker
	confirm  string
}

type repoSettingsCloudMsg struct {
	repos []*pb.RepoCloudControl
	err   error
}

func (m RepoSettingsModel) loadCloudAccess() tea.Cmd {
	c, ok := m.client.(RepoCloudClient)
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		repos, err := c.ListRepoCloudControls(ctx)
		return repoSettingsCloudMsg{repos: repos, err: err}
	}
}

// matchRepoCloudControl finds this repo's local identity by checkout, falling
// back to its origin.
func matchRepoCloudControl(repo *pb.Repo, entries []*pb.RepoCloudControl) *pb.RepoCloudControl {
	for _, entry := range entries {
		if entry != nil && repo.GetLocalPath() != "" && filepath.Clean(entry.Checkout) == filepath.Clean(repo.GetLocalPath()) {
			return entry
		}
	}
	for _, entry := range entries {
		if entry != nil && repo.GetOriginUrl() != "" && entry.OriginUrl == repo.GetOriginUrl() {
			return entry
		}
	}
	return nil
}

func (m RepoSettingsModel) applyCloudLoaded(msg repoSettingsCloudMsg) RepoSettingsModel {
	if msg.err != nil {
		return m
	}
	s, err := config.Load()
	if err != nil {
		m.err = err
		return m
	}
	m.cloud.identity = matchRepoCloudControl(m.repo, msg.repos)
	m.cloud.settings = s
	return m
}

func (m RepoSettingsModel) cloudRowVisible() bool { return m.cloud.identity != nil }

func cloudIdentity(entry *pb.RepoCloudControl) config.RepoIdentity {
	return config.RepoIdentity{Host: entry.Host, ProviderRepoID: entry.ProviderRepoId, IsIDVerified: entry.IsIdVerified, LocalPath: entry.Checkout, Name: entry.Name}
}

func (m RepoSettingsModel) cloudChoice() string {
	return config.RepoCloudControlChoice(m.cloud.settings, cloudIdentity(m.cloud.identity))
}

func (m RepoSettingsModel) cloudValue() string {
	mode, _ := config.ResolveRepoCloudControl(m.cloud.settings, cloudIdentity(m.cloud.identity))
	label := config.CloudControlLabel(mode)
	if m.cloudChoice() == ui.CloudAccessInherit {
		return label + ui.StyleSubtle.Render(" · same as this computer")
	}
	return ui.StyleEmphasis.Render(label)
}

func (m RepoSettingsModel) openCloudPicker() RepoSettingsModel {
	title := "What can the cloud do with " + m.repo.DisplayName + "?"
	m.cloud.picker = ui.NewCloudAccessPicker(title, m.cloudChoice(), config.MachineCloudControl(m.cloud.settings))
	return m
}

func (m RepoSettingsModel) updateCloudOverlay(msg tea.KeyMsg) RepoSettingsModel {
	if m.cloud.confirm != "" {
		switch msg.String() {
		case "y", "Y", "enter":
			mode := m.cloud.confirm
			m.cloud.confirm = ""
			return m.saveCloudAccess(mode)
		case "n", "N", "esc":
			m.cloud.confirm = ""
		}
		return m
	}
	picker, mode, chosen := m.cloud.picker.Update(msg)
	m.cloud.picker = picker
	switch {
	case chosen && ui.CloudAccessGrantsFull(mode, config.MachineCloudControl(m.cloud.settings)):
		m.cloud.confirm = mode
	case chosen:
		return m.saveCloudAccess(mode)
	}
	return m
}

// saveCloudAccess writes mode to the local settings file only. A refused or
// failed save leaves the shown settings untouched.
func (m RepoSettingsModel) saveCloudAccess(mode string) RepoSettingsModel {
	s, err := config.Load()
	if err == nil {
		err = config.SetRepoCloudControl(&s, cloudIdentity(m.cloud.identity), mode)
	}
	if err == nil {
		err = config.Save(s)
	}
	if err != nil {
		m.err = fmt.Errorf("cloud access: %w", err)
		return m
	}
	m.cloud.settings = s
	m.err = nil
	return m
}

func (m RepoSettingsModel) cloudOverlayView() (string, bool) {
	switch {
	case m.cloud.confirm != "":
		return ui.StyleTitle.Render("Allow full access?") + "\n\n" +
			lipgloss.NewStyle().Padding(0, 2).Width(m.width).Render(config.FullCloudControlWarning) + "\n" +
			ui.ActionBarWidth(m.width, []string{"[y/enter] confirm", "[n/esc] cancel"}), true
	case m.cloud.picker.Open:
		return m.cloud.picker.View(m.width), true
	}
	return "", false
}
