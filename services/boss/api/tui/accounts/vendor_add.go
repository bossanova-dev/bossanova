package accounts

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/telemetry"
	"github.com/recurser/bossalib/models"
)

// vendorAdd is the add-a-vendor-key flow for Claude: choose where the key goes
// (an existing pool, a preset or a custom endpoint), give whatever that choice
// leaves open, label the account, paste the key and read the daemon's add-time
// check. It is a step machine hosted by AgentAccountRegisterModel, entered from
// its provider chooser, so it needs no route of its own.
//
// KEY SAFETY: the key is typed into a masked input and read exactly once, when
// the user submits. From then on it lives only in the request the add command
// carries; the input is cleared, no model field holds it, and every error text
// is scrubbed of it before it reaches a message. Nothing here logs.
type vendorAdd struct {
	client    VendorClient
	ctx       context.Context
	cancel    context.CancelFunc
	telemetry telemetry.Client

	step vendorStep
	// loadErr is why the pools could not be listed.
	loadErr error
	pools   []agentcred.PoolSummary

	targets []vendorTarget
	cursor  int

	choices  vendorChoices
	fields   []vendorField
	fieldIdx int
	// modelCursor is the picker's row: a preset model, or "Other…" last.
	modelCursor int

	input    textinput.Model
	inputErr string

	added *pb.AgentAccount
	// failure is the daemon's refusal, verbatim apart from the key being
	// scrubbed out of it.
	failure string

	exit  vendorExit
	width int
}

type vendorStep int

const (
	// vendorStepLoading probes the daemon and lists the pools.
	vendorStepLoading vendorStep = iota
	// vendorStepUnsupported: the daemon cannot add a key to a pool by name.
	vendorStepUnsupported
	// vendorStepLoadFailed: the probe or the listing failed.
	vendorStepLoadFailed
	// vendorStepTarget chooses a pool or a preset.
	vendorStepTarget
	// vendorStepField asks for one value the target left open.
	vendorStepField
	vendorStepLabel
	vendorStepKey
	// vendorStepSubmitting waits for the daemon's add-time check.
	vendorStepSubmitting
	vendorStepResult
)

// vendorOtherModel is the picker's last row: a model the preset does not list.
const vendorOtherModel = "Other…"

// vendorExit tells the host how the flow ended.
type vendorExit int

const (
	vendorExitNone vendorExit = iota
	// vendorExitCancel leaves without refreshing the account list.
	vendorExitCancel
	// vendorExitDone leaves after an account was added, so the list refreshes.
	vendorExitDone
)

// vendorLoadedMsg carries the capability probe and the account listing.
type vendorLoadedMsg struct {
	accounts    []*pb.AgentAccount
	unsupported bool
	err         error
}

// vendorAddedMsg carries the daemon's answer to the add. It never carries the
// key: failure is already scrubbed of it.
type vendorAddedMsg struct {
	account *pb.AgentAccount
	failure string
}

func newVendorAdd(c VendorClient, ctx context.Context, t telemetry.Client) vendorAdd {
	ti := textinput.New()
	ti.SetWidth(60)
	flowCtx, cancel := context.WithCancel(ctx)
	return vendorAdd{client: c, ctx: flowCtx, cancel: cancel, telemetry: t, input: ti}
}

// begin starts the probe and the listing.
func (v vendorAdd) begin() tea.Cmd {
	c, ctx := v.client, v.ctx
	return func() tea.Msg {
		ok, err := c.SupportsUpstreamPool(ctx)
		if err != nil {
			return vendorLoadedMsg{err: err}
		}
		if !ok {
			return vendorLoadedMsg{unsupported: true}
		}
		accts, err := c.ListAgentAccounts(ctx, "claude", false)
		return vendorLoadedMsg{accounts: accts, err: err}
	}
}

// textEntry reports whether a text input has focus.
func (v vendorAdd) textEntry() bool {
	switch v.step {
	case vendorStepField:
		return v.currentField() != vendorFieldModelPick
	case vendorStepLabel, vendorStepKey:
		return true
	case vendorStepLoading, vendorStepUnsupported, vendorStepLoadFailed, vendorStepTarget, vendorStepSubmitting, vendorStepResult:
		return false
	default:
		return false
	}
}

// busy reports whether a daemon call is in flight, so the host suppresses
// chords that would swap the view away from the result.
func (v vendorAdd) busy() bool {
	return v.step == vendorStepLoading || v.step == vendorStepSubmitting
}

func (v vendorAdd) currentField() vendorField { return v.fields[v.fieldIdx] }

func (v vendorAdd) update(msg tea.Msg) (vendorAdd, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width = msg.Width
		return v, nil
	case vendorLoadedMsg:
		return v.handleLoaded(msg), nil
	case vendorAddedMsg:
		return v.handleAdded(msg), nil
	case tea.KeyMsg:
		return v.handleKey(msg)
	}
	if v.textEntry() {
		var cmd tea.Cmd
		v.input, cmd = v.input.Update(msg)
		return v, cmd
	}
	return v, nil
}

func (v vendorAdd) handleLoaded(msg vendorLoadedMsg) vendorAdd {
	switch {
	case msg.err != nil:
		v.loadErr = msg.err
		v.step = vendorStepLoadFailed
	case msg.unsupported:
		v.step = vendorStepUnsupported
	default:
		v.pools = models.SummarizeAgentAccountPools(msg.accounts, time.Now())
		v.targets = buildVendorTargets(v.pools)
		v.cursor = 0
		v.step = vendorStepTarget
	}
	return v
}

func (v vendorAdd) handleAdded(msg vendorAddedMsg) vendorAdd {
	ui.CaptureTUIAction(v.ctx, v.telemetry, ui.TUIFeatureAgentAccounts, ui.TUIActionAgentAccountAdded, statusOf(msg.failure == ""))
	v.step = vendorStepResult
	v.added = msg.account
	v.failure = msg.failure
	return v
}

func statusOf(ok bool) ui.TUIStatus {
	if ok {
		return ui.TUIStatusSuccess
	}
	return ui.TUIStatusError
}

func (v vendorAdd) handleKey(msg tea.KeyMsg) (vendorAdd, tea.Cmd) {
	key := msg.String()
	switch v.step {
	case vendorStepLoading, vendorStepSubmitting:
		if key == "esc" || key == "ctrl+c" {
			return v.leave(vendorExitCancel), nil
		}
	case vendorStepUnsupported, vendorStepLoadFailed:
		if key == "esc" || key == "ctrl+c" || key == "enter" {
			return v.leave(vendorExitCancel), nil
		}
	case vendorStepResult:
		return v.handleResultKey(key)
	case vendorStepTarget:
		return v.handleTargetKey(key)
	case vendorStepField:
		if v.currentField() == vendorFieldModelPick {
			return v.handleModelPickKey(key)
		}
		return v.handleTextStep(msg, key, v.submitField)
	case vendorStepLabel:
		return v.handleTextStep(msg, key, v.submitLabel)
	case vendorStepKey:
		return v.handleTextStep(msg, key, v.submitKey)
	}
	return v, nil
}

func (v vendorAdd) leave(exit vendorExit) vendorAdd {
	if v.cancel != nil {
		v.cancel()
	}
	v.input.SetValue("")
	v.exit = exit
	return v
}

func (v vendorAdd) handleResultKey(key string) (vendorAdd, tea.Cmd) {
	switch {
	case v.failure == "" && (key == "enter" || key == "esc" || key == "ctrl+c"):
		return v.leave(vendorExitDone), nil
	case v.failure != "" && key == "enter":
		// Retry with the same choices; only the key is asked again.
		v.failure = ""
		v.added = nil
		return v.prepareKey()
	case v.failure != "" && (key == "esc" || key == "ctrl+c"):
		return v.leave(vendorExitCancel), nil
	}
	return v, nil
}

func (v vendorAdd) handleTargetKey(key string) (vendorAdd, tea.Cmd) {
	switch key {
	case "esc", "ctrl+c":
		return v.leave(vendorExitCancel), nil
	case "up", "k":
		if v.cursor > 0 {
			v.cursor--
		}
	case "down", "j":
		if v.cursor < len(v.targets)-1 {
			v.cursor++
		}
	case "enter", "space":
		v.choices = vendorChoices{target: v.targets[v.cursor]}
		v.fields = v.choices.target.fields()
		v.fieldIdx = 0
		if models := v.choices.target.presetModels(); len(models) == 1 {
			// One curated model leaves nothing to choose.
			v.choices.model = models[0]
		}
		return v.nextStep()
	}
	return v, nil
}

// modelOptions is the picker's rows: the preset's models, default first, then
// "Other…" for a model the preset does not list.
func (v vendorAdd) modelOptions() []string {
	return append(v.choices.target.presetModels(), vendorOtherModel)
}

func (v vendorAdd) handleModelPickKey(key string) (vendorAdd, tea.Cmd) {
	options := v.modelOptions()
	switch key {
	case "esc", "ctrl+c":
		return v.leave(vendorExitCancel), nil
	case "up", "k":
		if v.modelCursor > 0 {
			v.modelCursor--
		}
	case "down", "j":
		if v.modelCursor < len(options)-1 {
			v.modelCursor++
		}
	case "enter", "space":
		if v.modelCursor == len(options)-1 {
			// "Other…" turns this step into a typed model id.
			v.fields[v.fieldIdx] = vendorFieldModelText
			return v.nextStep()
		}
		v.choices.model = options[v.modelCursor]
		v.fieldIdx++
		return v.nextStep()
	}
	return v, nil
}

// handleTextStep runs the keys every text step shares: esc leaves, enter
// submits, anything else edits the input.
func (v vendorAdd) handleTextStep(msg tea.KeyMsg, key string, submit func() (vendorAdd, tea.Cmd)) (vendorAdd, tea.Cmd) {
	switch key {
	case "esc", "ctrl+c":
		return v.leave(vendorExitCancel), nil
	case "enter":
		return submit()
	}
	var cmd tea.Cmd
	v.input, cmd = v.input.Update(msg)
	v.inputErr = ""
	return v, cmd
}

func (v vendorAdd) submitField() (vendorAdd, tea.Cmd) {
	value := strings.TrimSpace(v.input.Value())
	field := v.currentField()
	if err := validateVendorField(field, value, v.pools); err != nil {
		v.inputErr = err.Error()
		return v, nil
	}
	switch field {
	case vendorFieldPoolName:
		v.choices.name = value
	case vendorFieldBaseURL:
		v.choices.baseURL = value
	case vendorFieldModelPick:
		// Chosen from a list, handled by handleModelPickKey.
	case vendorFieldModelText:
		v.choices.model = value
	}
	v.fieldIdx++
	return v.nextStep()
}

func (v vendorAdd) submitLabel() (vendorAdd, tea.Cmd) {
	label := strings.TrimSpace(v.input.Value())
	if label == "" {
		label = v.choices.defaultLabel()
	}
	v.choices.label = label
	return v.prepareKey()
}

// submitKey reads the key once, clears the input and hands the key to the add
// command. The key is not stored anywhere on the model.
func (v vendorAdd) submitKey() (vendorAdd, tea.Cmd) {
	key := strings.TrimSpace(v.input.Value())
	if key == "" {
		v.inputErr = "An API key is required."
		return v, nil
	}
	v.input.SetValue("")
	v.inputErr = ""
	v.step = vendorStepSubmitting
	return v, v.addCmd(key)
}

// addCmd sends the add. Every string that leaves it is scrubbed of the key.
func (v vendorAdd) addCmd(key string) tea.Cmd {
	req, reqErr := v.choices.request(key)
	c, ctx := v.client, v.ctx
	return func() tea.Msg {
		if reqErr != nil {
			return vendorAddedMsg{failure: redactKey("Error: "+reqErr.Error(), key)}
		}
		account, err := c.AddAgentAccount(ctx, req)
		if err != nil {
			return vendorAddedMsg{failure: redactKey(ui.RPCErrorMessage(err), key)}
		}
		return vendorAddedMsg{account: account}
	}
}

// nextStep moves to the next open field, or to the label once none is left.
func (v vendorAdd) nextStep() (vendorAdd, tea.Cmd) {
	if v.fieldIdx < len(v.fields) {
		v.step = vendorStepField
		v.inputErr = ""
		if v.currentField() == vendorFieldModelPick {
			v.modelCursor = 0
			return v, nil
		}
		v.input.SetValue("")
		v.input.EchoMode = textinput.EchoNormal
		v.input.Placeholder = ""
		cmd := v.input.Focus()
		return v, cmd
	}
	v.choices = v.choices.resolvePool(v.pools)
	v.step = vendorStepLabel
	v.inputErr = ""
	v.input.SetValue("")
	v.input.EchoMode = textinput.EchoNormal
	v.input.Placeholder = v.choices.defaultLabel()
	cmd := v.input.Focus()
	return v, cmd
}

// prepareKey readies the masked, focused key input.
func (v vendorAdd) prepareKey() (vendorAdd, tea.Cmd) {
	v.step = vendorStepKey
	v.inputErr = ""
	v.input.SetValue("")
	v.input.Placeholder = ""
	v.input.EchoMode = textinput.EchoPassword
	cmd := v.input.Focus()
	return v, cmd
}

// --- Hosting in AgentAccountRegisterModel ---

// startVendor enters the vendor flow. A client that cannot probe or add vendor
// keys fails the flow on its first screen rather than at the key.
func (m AgentAccountRegisterModel) startVendor() (AgentAccountRegisterModel, tea.Cmd) {
	c, ok := m.client.(VendorClient)
	if !ok {
		m.err = errVendorUnavailable
		m.state = registerStateError
		return m, nil
	}
	m.vendor = newVendorAdd(c, m.ctx, m.telemetry)
	m.vendor.width = m.width
	m.state = registerStateVendor
	return m, m.vendor.begin()
}

// updateVendor feeds msg to the vendor flow and reads how it ended: a
// cancelled flow pops back, a completed add marks the model done so the App
// returns to a refreshed list.
func (m AgentAccountRegisterModel) updateVendor(msg tea.Msg) (AgentAccountRegisterModel, tea.Cmd) {
	var cmd tea.Cmd
	m.vendor, cmd = m.vendor.update(msg)
	switch m.vendor.exit {
	case vendorExitCancel:
		m.cancelled = true
	case vendorExitDone:
		m.done = true
	case vendorExitNone:
	}
	return m, cmd
}
