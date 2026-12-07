package repos

import (
	"context"
	"errors"
	"fmt"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

type setupGeneration struct{ _ byte }

type setupFieldsMsg struct {
	generation *setupGeneration
	repo       *pb.Repo
	fields     []*pb.RepoSetupField
	err        error
}
type setupChecksMsg struct {
	generation *setupGeneration
	checks     []*pb.SetupCheck
}
type setupSavedMsg struct {
	generation *setupGeneration
	repo       *pb.Repo
	err        error
}
type setupOpenedMsg struct {
	generation *setupGeneration
	err        error
}

type RepoSetupModel struct {
	setupPRConfirm                                            ui.ConfirmPrompt
	setupPRStatus                                             string
	generation                                                *setupGeneration
	client                                                    SetupClient
	ctx                                                       context.Context
	repo                                                      *pb.Repo
	fields                                                    []*pb.RepoSetupField
	checks                                                    []*pb.SetupCheck
	table                                                     ui.Table
	width, height                                             int
	questionOffset                                            int
	loaded, checksLoaded, done, focused, saving, trustConfirm bool
	hasProjection                                             bool
	editing                                                   string
	input                                                     textinput.Model
	err                                                       error
	githubActions                                             GitHubActions
}

func NewRepoSetupModel(c SetupClient, ctx context.Context, repo *pb.Repo) RepoSetupModel {
	return RepoSetupModel{generation: &setupGeneration{}, client: c, ctx: ctx, repo: repo, table: ui.NewBossTable(nil, nil, 0), input: textinput.New()}
}
func (m RepoSetupModel) Init() tea.Cmd { return tea.Batch(m.loadFields(), m.loadChecks()) }
func (m RepoSetupModel) loadFields() tea.Cmd {
	return func() tea.Msg {
		repos, err := m.client.ListRepos(m.ctx)
		if err != nil {
			return setupFieldsMsg{generation: m.generation, err: fmt.Errorf("refresh repository settings: %w", err)}
		}
		for _, repo := range repos {
			if repo.GetId() == m.repo.GetId() {
				r, err := m.client.GetRepoSetup(m.ctx, repo.GetId())
				return setupFieldsMsg{generation: m.generation, repo: repo, fields: r.GetFields(), err: err}
			}
		}
		return setupFieldsMsg{generation: m.generation, err: errors.New("repository is no longer available")}
	}
}
func (m RepoSetupModel) loadChecks() tea.Cmd {
	return func() tea.Msg {
		r, _ := m.client.ListSetupChecks(m.ctx, &pb.ListSetupChecksRequest{RepoId: m.repo.GetId()})
		return setupChecksMsg{generation: m.generation, checks: r.GetChecks()}
	}
}
func (m RepoSetupModel) save(r *pb.UpdateRepoRequest) (RepoSetupModel, tea.Cmd) {
	m.saving = true
	m.err = nil
	m.buildTable()
	return m, func() tea.Msg {
		repo, e := m.client.UpdateRepo(m.ctx, r)
		return setupSavedMsg{generation: m.generation, repo: repo, err: e}
	}
}

//nolint:ireturn // Bubble Tea requires tea.Model in its Update contract.
func (m RepoSetupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	switch msg := msg.(type) {
	case setupPRMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.saving = false
		m.err = msg.err
		if msg.err == nil {
			m.setupPRStatus = setupPRStatus(msg.result)
		}
		m.buildTable()
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
	case setupFieldsMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.loaded = true
		m.saving = false
		m.err = msg.err
		if rpcerr.KindOf(msg.err) == rpcerr.Unimplemented {
			m.done = true
			return m, nil
		}
		if msg.err == nil {
			if msg.repo != nil {
				m.repo = msg.repo
			}
			m.hasProjection = true
			m.fields = msg.fields
		} else {
			m.hasProjection = false
			m.fields = nil
		}
		m.buildTable()
	case setupChecksMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.checksLoaded = true
		m.checks = msg.checks
		m.buildTable()
	case setupSavedMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.err = msg.err
		if msg.err != nil {
			m.saving = false
			m.buildTable()
			return m, nil
		}
		m.repo = msg.repo
		m.checksLoaded = false
		return m, tea.Batch(m.loadFields(), m.loadChecks())
	case setupOpenedMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.err = msg.err
		m.buildTable()
	case tea.KeyPressMsg:
		if m.setupPRConfirm.Active {
			return m.updateSetupPRConfirm(msg)
		}
		return m.updateKey(msg)
	default:
		if m.editing != "" {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}
func (m RepoSetupModel) updateKey(msg tea.KeyPressMsg) (RepoSetupModel, tea.Cmd) {
	if m.saving {
		return m, nil
	}
	if m.editing != "" {
		return m.updateScript(msg)
	}
	if m.trustConfirm {
		return m.updateTrustConfirm(msg)
	}
	switch msg.String() {
	case "p":
		return m.confirmSetupPR()
	case "pgup":
		m.scrollQuestions(-1)
	case "pgdown":
		m.scrollQuestions(1)
	case "esc":
		m.done = true
	case "enter":
		if !m.loaded {
			return m, nil
		}
		if !m.focused && !m.checksLoaded && m.hasProjection {
			return m, nil
		}
		if !m.focused || m.err != nil && !m.hasProjection {
			m.done = true
			return m, nil
		}
		return m.editCurrent()
	case "tab", "shift+tab":
		m.focused = !m.focused
		m.buildTable()
	case "down", "j":
		if !m.focused {
			m.focused = true
		} else if m.table.Cursor() >= len(m.fields)-1 {
			m.focused = false
		} else {
			m.table.MoveDown(1)
		}
		m.buildTable()
	case "up", "k":
		if !m.focused {
			m.focused = true
			m.table.SetCursor(len(m.fields) - 1)
		} else if m.table.Cursor() == 0 {
			m.focused = false
		} else {
			m.table.MoveUp(1)
		}
		m.buildTable()
	case "t":
		for _, f := range m.fields {
			if f.GetKey() == "is_trusted" && f.GetSource() == pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS {
				return m.toggleTrust()
			}
		}
	case "m":
		return m, func() tea.Msg {
			if m.githubActions == nil {
				return setupOpenedMsg{generation: m.generation, err: errors.New("browser unavailable")}
			}
			return setupOpenedMsg{generation: m.generation, err: m.githubActions.OpenURL("https://docs.bossanova.dev/guides/pr-lifecycle")}
		}
	}
	return m, nil
}
func (m RepoSetupModel) editCurrent() (RepoSetupModel, tea.Cmd) {
	i := m.table.Cursor()
	if i < 0 || i >= len(m.fields) {
		return m, nil
	}
	f := m.fields[i]
	if f.GetSource() != pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS {
		return m, nil
	}
	r := &pb.UpdateRepoRequest{Id: m.repo.GetId()}
	switch f.GetKey() {
	case "can_auto_merge":
		r.CanAutoMerge = proto.Bool(!m.repo.GetCanAutoMerge())
	case "can_auto_merge_dependabot":
		r.CanAutoMergeDependabot = proto.Bool(!m.repo.GetCanAutoMergeDependabot())
	case "can_auto_repair":
		r.CanAutoRepair = proto.Bool(!m.repo.GetCanAutoRepair())
	case "is_trusted":
		return m.toggleTrust()
	case "merge_strategy":
		next := mergeStrategies[0]
		for i, s := range mergeStrategies {
			if s == m.repo.GetMergeStrategy() {
				next = mergeStrategies[(i+1)%len(mergeStrategies)]
				break
			}
		}
		r.MergeStrategy = &next
	case "setup_script", "serve_script":
		m.editing = f.GetKey()
		m.input.SetValue(f.GetValue())
		m.input.SetWidth(max(1, m.width-8))
		return m, m.input.Focus()
	default:
		return m, nil
	}
	return m.save(r)
}
func (m RepoSetupModel) Done() bool            { return m.done }
func (m RepoSetupModel) TextEntryActive() bool { return m.editing != "" }
func (m RepoSetupModel) Width() int            { return m.width }
func (m RepoSetupModel) Height() int           { return m.height }
func (m RepoSetupModel) Repo() *pb.Repo        { return m.repo }
func (m *RepoSetupModel) SetHeight(h int)      { m.height = h; m.buildTable() }
func (m *RepoSetupModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.input.SetWidth(max(1, w-8))
	m.buildTable()
}
func (m *RepoSetupModel) SetGitHubActions(a GitHubActions) { m.githubActions = a }

func (m RepoSetupModel) updateScript(msg tea.KeyPressMsg) (RepoSetupModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.editing = ""
		m.input.Blur()
		return m, nil
	case "enter":
		r := &pb.UpdateRepoRequest{Id: m.repo.GetId()}
		v := m.input.Value()
		if m.editing == "setup_script" {
			r.SetupScript = &v
		} else {
			r.ServeScript = &v
		}
		m.editing = ""
		m.input.Blur()
		return m.save(r)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}
func (m RepoSetupModel) updateTrustConfirm(msg tea.KeyPressMsg) (RepoSetupModel, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		m.trustConfirm = false
		return m.save(&pb.UpdateRepoRequest{Id: m.repo.GetId(), IsTrusted: proto.Bool(true)})
	case "n", "N", "esc":
		m.trustConfirm = false
	}
	return m, nil
}

func (m RepoSetupModel) toggleTrust() (RepoSetupModel, tea.Cmd) {
	if !m.repo.GetIsTrusted() {
		m.trustConfirm = true
		return m, nil
	}
	return m.save(&pb.UpdateRepoRequest{Id: m.repo.GetId(), IsTrusted: proto.Bool(false)})
}

func (m RepoSetupModel) Saving() bool { return m.saving }

func (m RepoSetupModel) Loading() bool { return m.repo != nil && (!m.loaded || !m.checksLoaded) }
