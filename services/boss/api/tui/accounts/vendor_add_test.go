package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// A fake key long enough that any fragment of it showing up on screen, its
// last four characters included, is unmistakable.
const vendorTestKey = "sk-vendor-SECRETKEY-0123456789-wxyz"

// vendorFake is a daemon that can be told whether it supports pool adds, which
// pools it holds and how it answers an add.
type vendorFake struct {
	*regAcctClient
	supported bool
	probeErr  error
	probes    int
}

func (f *vendorFake) SupportsUpstreamPool(context.Context) (bool, error) {
	f.probes++
	return f.supported, f.probeErr
}

func poolAccount(id, pool, baseURL string) *pb.AgentAccount {
	return &pb.AgentAccount{Id: id, Label: id, Provider: "claude", Status: "active", Health: "ok", UpstreamName: pool, UpstreamBaseUrl: baseURL}
}

func newVendorFake(accounts ...*pb.AgentAccount) *vendorFake {
	return &vendorFake{regAcctClient: &regAcctClient{listResult: accounts}, supported: true}
}

// twoPools holds deepseek (1 key) and zai (2 keys).
func twoPools() *vendorFake {
	return newVendorFake(
		poolAccount("ds1", "deepseek", "https://api.deepseek.com/anthropic"),
		poolAccount("zai1", "zai", "https://api.z.ai/api/anthropic"),
		poolAccount("zai2", "zai", "https://api.z.ai/api/anthropic"),
		&pb.AgentAccount{Id: "anthropic1", Provider: "claude", Status: "active"},
	)
}

func send(t *testing.T, m AgentAccountRegisterModel, msg tea.Msg) (AgentAccountRegisterModel, tea.Cmd) {
	t.Helper()
	upd, cmd := m.Update(msg)
	return upd.(AgentAccountRegisterModel), cmd
}

func pressKey(t *testing.T, m AgentAccountRegisterModel, code rune) (AgentAccountRegisterModel, tea.Cmd) {
	t.Helper()
	return send(t, m, tea.KeyPressMsg{Code: code})
}

func typeText(t *testing.T, m AgentAccountRegisterModel, text string) AgentAccountRegisterModel {
	t.Helper()
	for _, r := range text {
		m, _ = send(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// enterVendor opens the vendor flow from the provider chooser and delivers the
// probe and listing result.
func enterVendor(t *testing.T, fake *vendorFake) AgentAccountRegisterModel {
	t.Helper()
	m := NewAgentAccountRegisterModel(fake, context.Background())
	for range registerProviders {
		m, _ = pressKey(t, m, tea.KeyDown)
	}
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if m.state != registerStateVendor {
		t.Fatalf("state = %d, want the vendor flow", m.state)
	}
	if cmd == nil {
		t.Fatal("entering the vendor flow issued no probe")
	}
	m, _ = send(t, m, cmd())
	return m
}

// chooseTarget moves the target cursor to the row naming want and presses enter.
func chooseTarget(t *testing.T, m AgentAccountRegisterModel, want string) AgentAccountRegisterModel {
	t.Helper()
	for i, tg := range m.vendor.targets {
		if strings.HasPrefix(tg.row(), want) {
			for range i {
				m, _ = pressKey(t, m, tea.KeyDown)
			}
			m, _ = pressKey(t, m, tea.KeyEnter)
			return m
		}
	}
	t.Fatalf("no target row starts with %q; rows: %v", want, targetRows(m))
	return m
}

func targetRows(m AgentAccountRegisterModel) []string {
	rows := make([]string, len(m.vendor.targets))
	for i, tg := range m.vendor.targets {
		rows[i] = tg.row()
	}
	return rows
}

// submitKeyAndSettle types the test key at the key step, presses enter and delivers the
// daemon's answer.
func submitKeyAndSettle(t *testing.T, m AgentAccountRegisterModel) AgentAccountRegisterModel {
	t.Helper()
	if m.vendor.step != vendorStepKey {
		t.Fatalf("step = %d, want the key step", m.vendor.step)
	}
	m = typeText(t, m, vendorTestKey)
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if m.vendor.step != vendorStepSubmitting || cmd == nil {
		t.Fatalf("step = %d, cmd nil = %v; want a submit in flight", m.vendor.step, cmd == nil)
	}
	m, _ = send(t, m, cmd())
	return m
}

func lastAdd(t *testing.T, f *vendorFake) (*pb.AddAgentAccountRequest, *agentcred.UpstreamAdd) {
	t.Helper()
	if len(f.addReqs) == 0 {
		t.Fatal("no add reached the daemon")
	}
	req := f.addReqs[len(f.addReqs)-1]
	add, err := agentcred.ParseUpstreamAdd(req.GetCredential())
	if err != nil {
		t.Fatalf("the add credential is not an add request: %v", err)
	}
	return req, add
}

func viewText(m AgentAccountRegisterModel) string { return stripANSI(m.View().Content) }

func TestVendorAdd_ChooserOffersTheVendorRowLast(t *testing.T) {
	m := NewAgentAccountRegisterModel(newVendorFake(), context.Background())
	view := viewText(m)
	if !strings.Contains(view, vendorChoiceLabel) {
		t.Fatalf("provider chooser lacks the vendor row:\n%s", view)
	}
	for _, p := range registerProviders {
		if strings.Index(view, p) > strings.Index(view, vendorChoiceLabel) {
			t.Fatalf("vendor row should follow %q:\n%s", p, view)
		}
	}
}

func TestVendorAdd_ExistingPoolAsksOnlyLabelAndKey(t *testing.T) {
	fake := twoPools()
	m := enterVendor(t, fake)
	if view := viewText(m); !strings.Contains(view, "zai  2 keys") || !strings.Contains(view, "deepseek  1 key,") {
		t.Fatalf("pools should list with their key counts:\n%s", view)
	}
	m = chooseTarget(t, m, "zai  ")
	if m.vendor.step != vendorStepLabel {
		t.Fatalf("a pool needs no endpoint or model map; step = %d", m.vendor.step)
	}
	view := viewText(m)
	for _, asked := range []string{"Base URL", "Pool name", "Default model", "Authorization"} {
		if strings.Contains(view, asked) {
			t.Fatalf("an existing pool must not ask for %q:\n%s", asked, view)
		}
	}
	if !strings.Contains(view, "zai-3") {
		t.Fatalf("label step should default to the next slot in the pool:\n%s", view)
	}
	m, _ = pressKey(t, m, tea.KeyEnter) // accept the default label
	m = submitKeyAndSettle(t, m)

	req, add := lastAdd(t, fake)
	if req.GetProvider() != "claude" || req.GetLabel() != "zai-3" {
		t.Fatalf("request = %s/%s, want claude/zai-3", req.GetProvider(), req.GetLabel())
	}
	if add.Name != "zai" || add.BaseURL != "" || add.Models != (agentcred.ModelMap{}) || add.NewPool {
		t.Fatalf("an existing pool sends only its name: %+v", add)
	}
	if add.APIKey.Reveal() != vendorTestKey {
		t.Fatal("the key did not reach the daemon")
	}
	if view := viewText(m); !strings.Contains(view, "Added account") || !strings.Contains(view, "pool zai") || !strings.Contains(view, "3 keys") {
		t.Fatalf("success should name the account and the pool:\n%s", view)
	}
}

func TestVendorAdd_PresetFillsEndpointSchemeAndModels(t *testing.T) {
	fake := newVendorFake()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "Z.ai GLM")
	if m.vendor.step != vendorStepLabel {
		t.Fatalf("a complete preset asks nothing before the label; step = %d", m.vendor.step)
	}
	if view := viewText(m); !strings.Contains(view, "https://api.z.ai/api/anthropic") || !strings.Contains(view, "glm-5.4") {
		t.Fatalf("the preset's endpoint and model should be shown:\n%s", view)
	}
	m = typeText(t, m, "glm-main")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = submitKeyAndSettle(t, m)

	_, add := lastAdd(t, fake)
	if add.Name != "zai" || add.BaseURL != "https://api.z.ai/api/anthropic" || add.AuthScheme != agentcred.AuthSchemeBearer || add.Models.Default != "glm-5.4" || !add.NewPool {
		t.Fatalf("preset should fill the new pool request: %+v", add)
	}
	if m.vendor.exit != vendorExitNone {
		t.Fatal("the result screen stays until the user leaves it")
	}
}

func TestVendorAdd_PresetNamedLikeAnExistingPoolIsThatPool(t *testing.T) {
	m := enterVendor(t, twoPools())
	rows := targetRows(m)
	var zaiRows []string
	for _, r := range rows {
		if strings.Contains(r, "zai") {
			zaiRows = append(zaiRows, r)
		}
	}
	if len(zaiRows) != 1 || !strings.HasPrefix(zaiRows[0], "zai  2 keys") {
		t.Fatalf("zai should be offered once, as the existing pool: %v", rows)
	}
}

func TestVendorAdd_PresetWithSeveralModelsOpensThePickerDefaultFirst(t *testing.T) {
	fake := newVendorFake()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "OpenRouter")
	if m.vendor.step != vendorStepField || m.vendor.currentField() != vendorFieldModelPick {
		t.Fatalf("OpenRouter lists several models; the picker should open (step %d)", m.vendor.step)
	}
	preset, _ := agentcred.LookupUpstreamPreset("openrouter")
	view := viewText(m)
	for _, id := range preset.ModelChoices {
		if !strings.Contains(view, id) {
			t.Fatalf("the picker should list %q:\n%s", id, view)
		}
	}
	m, _ = pressKey(t, m, tea.KeyEnter) // the default
	if m.vendor.step != vendorStepLabel {
		t.Fatalf("step = %d, want the label straight after the model", m.vendor.step)
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)
	_, add := lastAdd(t, fake)
	if add.Name != preset.PoolName(preset.DefaultModel()) || add.BaseURL != "https://openrouter.ai/api" || add.Models != agentcred.SingleModel(preset.DefaultModel()) || !add.NewPool {
		t.Fatalf("OpenRouter request = %+v", add)
	}
}

func TestVendorAdd_PresetAndModelResolvingToAnExistingPoolJoinsIt(t *testing.T) {
	deepseek, _ := agentcred.LookupUpstreamPreset("deepseek")
	pool := deepseek.PoolName(deepseek.DefaultModel())
	fake := newVendorFake(poolAccount("dsf1", pool, deepseek.BaseURL))
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "DeepSeek")
	m, _ = pressKey(t, m, tea.KeyEnter) // the default model, whose pool exists
	view := viewText(m)
	if !strings.Contains(view, "Adding a key to pool "+pool) || !strings.Contains(view, pool+"-2") {
		t.Fatalf("a preset and model whose pool exists should join it:\n%s", view)
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)
	if _, add := lastAdd(t, fake); add.Name != pool || add.NewPool || add.BaseURL != "" || add.Models != (agentcred.ModelMap{}) {
		t.Fatalf("joining a pool sends its name only: %+v", add)
	}
}

func TestVendorAdd_PickerListsModelsDefaultFirstAndEndsWithOther(t *testing.T) {
	fake := newVendorFake()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "DeepSeek")
	if m.vendor.step != vendorStepField || m.vendor.currentField() != vendorFieldModelPick {
		t.Fatalf("several models should open the picker (step %d)", m.vendor.step)
	}
	view := viewText(m)
	if i, j := strings.Index(view, "deepseek-flash"), strings.Index(view, "deepseek-v4-pro"); i < 0 || j < 0 || i > j {
		t.Fatalf("the default model should lead the list:\n%s", view)
	}
	if !strings.Contains(view, "Other…") || strings.Contains(view, "Other"+strings.Repeat(".", 3)) {
		t.Fatalf("the picker ends with Other…:\n%s", view)
	}
	m, _ = pressKey(t, m, tea.KeyDown) // deepseek-v4-pro
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.vendor.step != vendorStepLabel {
		t.Fatalf("step = %d, want the label after the pick", m.vendor.step)
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)
	if _, add := lastAdd(t, fake); add.Models != agentcred.SingleModel("deepseek-v4-pro") {
		t.Fatalf("the picked model should serve every tier: %+v", add.Models)
	}
}

func TestVendorAdd_OtherModelTakesATypedId(t *testing.T) {
	fake := newVendorFake()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "DeepSeek")
	for range m.vendor.modelOptions()[1:] {
		m, _ = pressKey(t, m, tea.KeyDown)
	}
	m, _ = pressKey(t, m, tea.KeyEnter) // Other…
	if m.vendor.currentField() != vendorFieldModelText || !m.TextEntryActive() {
		t.Fatalf("Other… should ask for a typed model id (field %d)", m.vendor.currentField())
	}
	m = typeText(t, m, "multi-experimental")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)
	if _, add := lastAdd(t, fake); add.Models != agentcred.SingleModel("multi-experimental") {
		t.Fatalf("typed model = %+v", add.Models)
	}
}

func TestVendorAdd_ExistingPoolNeverAsksForAModel(t *testing.T) {
	m := enterVendor(t, twoPools())
	m = chooseTarget(t, m, "zai  ")
	if m.vendor.step != vendorStepLabel || strings.Contains(viewText(m), "Model") {
		t.Fatalf("a pool already has its model; step=%d\n%s", m.vendor.step, viewText(m))
	}
}

func TestVendorAdd_CustomAsksPoolEndpointAndOneModel(t *testing.T) {
	fake := twoPools()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "Custom")

	want := []vendorField{vendorFieldPoolName, vendorFieldBaseURL, vendorFieldModelText}
	if fmt.Sprint(m.vendor.fields) != fmt.Sprint(want) {
		t.Fatalf("custom fields = %v, want %v", m.vendor.fields, want)
	}

	m = typeText(t, m, "mine")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = typeText(t, m, "not a url")
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.vendor.currentField() != vendorFieldBaseURL || m.vendor.inputErr == "" {
		t.Fatalf("a bad base URL should be refused on its own step; err=%q", m.vendor.inputErr)
	}
	for range len("not a url") {
		m, _ = pressKey(t, m, tea.KeyBackspace)
	}
	m = typeText(t, m, "https://llm.example.com/anthropic")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = typeText(t, m, "big-model")
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.vendor.step != vendorStepLabel {
		t.Fatalf("step = %d, want the label", m.vendor.step)
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)

	_, add := lastAdd(t, fake)
	if add.Name != "mine" || add.BaseURL != "https://llm.example.com/anthropic" || add.Models != agentcred.SingleModel("big-model") || !add.NewPool {
		t.Fatalf("custom request = %+v", add)
	}
	if add.AuthScheme != "" && add.AuthScheme != agentcred.AuthSchemeBearer {
		t.Fatalf("custom endpoints take the default bearer scheme, got %q", add.AuthScheme)
	}
}

// The TUI never shows a model map or per-tier fields, in any step.
func TestVendorAdd_NeverShowsAModelMapOrTiers(t *testing.T) {
	m := enterVendor(t, twoPools())
	banned := []string{"model map", "Opus", "Sonnet", "Haiku", "tier", "x-api-key", "Authorization"}
	check := func(stage string, m AgentAccountRegisterModel) {
		t.Helper()
		view := viewText(m)
		for _, b := range banned {
			if strings.Contains(view, b) {
				t.Fatalf("%s shows %q:\n%s", stage, b, view)
			}
		}
	}
	check("target list", m)
	for _, target := range []string{"Custom", "DeepSeek", "OpenRouter", "Kimi", "zai  "} {
		step := chooseTarget(t, m, target)
		for range 8 {
			check(target, step)
			if step.vendor.step == vendorStepKey {
				break
			}
			if step.vendor.step == vendorStepField {
				switch step.vendor.currentField() {
				case vendorFieldPoolName:
					step = typeText(t, step, "fresh")
				case vendorFieldBaseURL:
					step = typeText(t, step, "https://x.example.com")
				case vendorFieldModelText:
					step = typeText(t, step, "some-model")
				case vendorFieldModelPick:
				}
			}
			step, _ = pressKey(t, step, tea.KeyEnter)
		}
		if step.vendor.step != vendorStepKey {
			t.Fatalf("%s never reached the key step (step %d)", target, step.vendor.step)
		}
	}
}

func TestVendorAdd_NewPoolIsNeverImplicit(t *testing.T) {
	// With pools present, a pool name that is not in the list can only come
	// from the custom path, and it is sent as a new pool on purpose.
	fake := twoPools()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "Custom")
	m = typeText(t, m, "zia") // a typo of zai
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.vendor.currentField() != vendorFieldBaseURL {
		t.Fatalf("a typo'd name is a new pool and goes on to ask for its endpoint; step=%d", m.vendor.step)
	}
	if view := viewText(m); !strings.Contains(view, "Pool name zia") {
		t.Fatalf("the new pool's name should be visible before the key is asked:\n%s", view)
	}

	// An existing name typed into the custom path is refused here, pointing at the list.
	m = enterVendor(t, fake)
	m = chooseTarget(t, m, "Custom")
	m = typeText(t, m, "zai")
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.vendor.currentField() != vendorFieldPoolName || !strings.Contains(m.vendor.inputErr, "already exists") {
		t.Fatalf("an existing pool name must not start a second pool; err=%q", m.vendor.inputErr)
	}
}

func TestVendorAdd_ExistingPoolRequestIsNeverANewPool(t *testing.T) {
	fake := twoPools()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "deepseek  ")
	m, _ = pressKey(t, m, tea.KeyEnter)
	_ = submitKeyAndSettle(t, m)
	if _, add := lastAdd(t, fake); add.NewPool {
		t.Fatal("adding to a listed pool must not carry new_pool")
	}
}

func TestVendorAdd_DaemonWithoutPoolSupportShowsMessageNotForm(t *testing.T) {
	fake := twoPools()
	fake.supported = false
	m := enterVendor(t, fake)
	view := viewText(m)
	if !strings.Contains(view, "cannot add a key to a vendor pool") || !strings.Contains(view, "Upgrade bossd") {
		t.Fatalf("an unsupported daemon should be told to upgrade:\n%s", view)
	}
	for _, form := range []string{"Where does the key go?", "API key", "Label for this account"} {
		if strings.Contains(view, form) {
			t.Fatalf("the form must not open on an unsupported daemon (%q):\n%s", form, view)
		}
	}
	if m.vendor.textEntry() {
		t.Fatal("no input should be live")
	}
	m, _ = pressKey(t, m, tea.KeyDown) // the chooser is gone; keys do nothing
	if fake.addCount() != 0 {
		t.Fatal("nothing may be sent")
	}
	m, _ = pressKey(t, m, tea.KeyEscape)
	if !m.Cancelled() {
		t.Fatal("esc should leave")
	}
}

func TestVendorAdd_ProbeFailureIsShownAsAnError(t *testing.T) {
	fake := newVendorFake()
	fake.probeErr = errors.New("bossd unreachable")
	m := enterVendor(t, fake)
	if view := viewText(m); !strings.Contains(view, "bossd unreachable") || strings.Contains(view, "Where does the key go?") {
		t.Fatalf("a failed probe should show its error and no form:\n%s", view)
	}
}

func TestVendorAdd_ClientWithoutVendorSupportErrors(t *testing.T) {
	m := NewAgentAccountRegisterModel(&regAcctClient{}, context.Background())
	for range registerProviders {
		m, _ = pressKey(t, m, tea.KeyDown)
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	if m.state != registerStateError || !strings.Contains(viewText(m), "cannot add a vendor key") {
		t.Fatalf("state=%d view:\n%s", m.state, viewText(m))
	}
}

func TestVendorAdd_RefusalIsShownVerbatimAndRetryAsksOnlyTheKey(t *testing.T) {
	fake := twoPools()
	refusal := `upstream "zia" does not exist; existing pools: deepseek (1 key), zai (2 keys); to add a key to one of them use its name, or pass --new-pool (MCP: new_pool) to create "zia"`
	fake.addErr = errors.New(refusal)
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "zai  ")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = submitKeyAndSettle(t, m)

	if m.vendor.step != vendorStepResult || m.Done() {
		t.Fatalf("a refusal is a result screen, not completion; step=%d done=%v", m.vendor.step, m.Done())
	}
	view := strings.Join(strings.Fields(viewText(m)), " ")
	if !strings.Contains(view, strings.Join(strings.Fields(refusal), " ")) || !strings.Contains(view, "Nothing was stored") {
		t.Fatalf("the daemon's refusal should appear verbatim:\n%s", view)
	}

	m, _ = pressKey(t, m, tea.KeyEnter) // try again
	if m.vendor.step != vendorStepKey || m.vendor.input.Value() != "" || !m.TextEntryActive() {
		t.Fatalf("retry should reopen an empty key input; step=%d value=%q", m.vendor.step, m.vendor.input.Value())
	}
	fake.addErr = nil
	m = submitKeyAndSettle(t, m)
	if fake.addCount() != 2 {
		t.Fatalf("adds = %d, want 2", fake.addCount())
	}
	m, _ = pressKey(t, m, tea.KeyEnter)
	if !m.Done() || m.Cancelled() {
		t.Fatalf("leaving a successful add should mark the flow done; done=%v cancelled=%v", m.Done(), m.Cancelled())
	}
}

func TestVendorAdd_EscapeAfterRefusalCancelsWithoutRefresh(t *testing.T) {
	fake := newVendorFake()
	fake.addErr = errors.New("endpoint rejected the key")
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "Z.ai GLM")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = submitKeyAndSettle(t, m)
	m, _ = pressKey(t, m, tea.KeyEscape)
	if !m.Cancelled() || m.Done() {
		t.Fatalf("cancelled=%v done=%v", m.Cancelled(), m.Done())
	}
}

func TestVendorAdd_EmptyKeyIsRefusedInPlace(t *testing.T) {
	fake := newVendorFake()
	m := enterVendor(t, fake)
	m = chooseTarget(t, m, "Z.ai GLM")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m, cmd := pressKey(t, m, tea.KeyEnter)
	if m.vendor.step != vendorStepKey || cmd != nil || fake.addCount() != 0 || !strings.Contains(viewText(m), "API key is required") {
		t.Fatalf("an empty key must not be sent; step=%d adds=%d", m.vendor.step, fake.addCount())
	}
}

func TestVendorAdd_EscapeWhileCheckingCancelsTheCall(t *testing.T) {
	m := enterVendor(t, newVendorFake())
	m = chooseTarget(t, m, "Z.ai GLM")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m = typeText(t, m, vendorTestKey)
	m, _ = pressKey(t, m, tea.KeyEnter)
	if !m.FlowRunning() {
		t.Fatal("a check in flight should count as running, so chords that swap the view are held off")
	}
	ctx := m.vendor.ctx
	m, _ = pressKey(t, m, tea.KeyEscape)
	if !m.Cancelled() || ctx.Err() == nil {
		t.Fatalf("esc should cancel the flow and its context; cancelled=%v ctxErr=%v", m.Cancelled(), ctx.Err())
	}
}

// The key is typed into a masked input and read once. No step's view shows any
// of it, the model keeps none of it after submit, and an error that echoes it
// is scrubbed before it is shown.
func TestVendorAdd_KeyIsNeverRendered(t *testing.T) {
	fake := newVendorFake()
	fake.addErr = fmt.Errorf("endpoint rejected key %s", vendorTestKey)
	m := enterVendor(t, fake)
	m.width, m.vendor.width = 100, 100

	leaks := func(stage string, m AgentAccountRegisterModel) {
		t.Helper()
		view := viewText(m)
		for _, frag := range []string{vendorTestKey, "SECRETKEY", "0123456789", "wxyz"} {
			if strings.Contains(view, frag) {
				t.Fatalf("%s: the view shows %q:\n%s", stage, frag, view)
			}
		}
	}

	leaks("target list", m)
	m = chooseTarget(t, m, "Custom")
	leaks("pool name field", m)
	m = typeText(t, m, "mine")
	m, _ = pressKey(t, m, tea.KeyEnter)
	leaks("base URL field", m)
	m = typeText(t, m, "https://llm.example.com")
	m, _ = pressKey(t, m, tea.KeyEnter)
	leaks("model field", m)
	m = typeText(t, m, "big-model")
	m, _ = pressKey(t, m, tea.KeyEnter)
	leaks("label", m)
	m, _ = pressKey(t, m, tea.KeyEnter)

	if m.vendor.step != vendorStepKey {
		t.Fatalf("step = %d, want the key step", m.vendor.step)
	}
	m = typeText(t, m, vendorTestKey)
	view := viewText(m)
	leaks("key step with the key typed", m)
	if !strings.Contains(view, "***") {
		t.Fatalf("the key input should show a mask while typing:\n%s", view)
	}

	m, cmd := pressKey(t, m, tea.KeyEnter)
	leaks("submitting", m)
	if m.vendor.input.Value() != "" {
		t.Fatal("the input must be cleared at submit")
	}
	if strings.Contains(fmt.Sprintf("%+v", m.vendor), vendorTestKey) {
		t.Fatal("the model still holds the key after submit")
	}
	msg := cmd()
	added, ok := msg.(vendorAddedMsg)
	if !ok {
		t.Fatalf("msg = %T", msg)
	}
	if strings.Contains(added.failure, vendorTestKey) || !strings.Contains(added.failure, "endpoint rejected key") {
		t.Fatalf("the refusal should arrive scrubbed of the key but otherwise intact: %q", added.failure)
	}
	m, _ = send(t, m, msg)
	leaks("failure result", m)
	if strings.Contains(fmt.Sprintf("%+v", m.vendor), vendorTestKey) {
		t.Fatal("the model holds the key after the refusal")
	}

	// A retry opens an empty masked input, and a success view is clean too.
	m, _ = pressKey(t, m, tea.KeyEnter)
	leaks("retry key step", m)
	fake.addErr = nil
	m = submitKeyAndSettle(t, m)
	leaks("success result", m)
	if strings.Contains(fmt.Sprintf("%+v", m.vendor), vendorTestKey) {
		t.Fatal("the model holds the key after success")
	}
}

func TestVendorAdd_PastedKeyIsMaskedToo(t *testing.T) {
	m := enterVendor(t, newVendorFake())
	m = chooseTarget(t, m, "Z.ai GLM")
	m, _ = pressKey(t, m, tea.KeyEnter)
	m, _ = send(t, m, tea.PasteMsg{Content: vendorTestKey})
	if view := viewText(m); strings.Contains(view, "SECRETKEY") || !strings.Contains(view, "***") {
		t.Fatalf("a pasted key must be masked:\n%s", view)
	}
}

func TestRedactKey(t *testing.T) {
	if got := redactKey("bad "+vendorTestKey+" and "+vendorTestKey, vendorTestKey); strings.Contains(got, "SECRETKEY") {
		t.Fatalf("redactKey left the key: %q", got)
	}
	if got := redactKey("plain", ""); got != "plain" {
		t.Fatalf("redactKey with no key = %q", got)
	}
}

func TestBuildVendorTargets_PoolsFirstThenPresetsWithoutDuplicates(t *testing.T) {
	pools := []agentcred.PoolSummary{{Name: "deepseek", Keys: 1}, {Name: "mine", Keys: 2}}
	targets := buildVendorTargets(pools)
	var names []string
	for _, tg := range targets {
		if tg.kind == vendorTargetPool {
			names = append(names, "pool:"+tg.pool.Name)
		} else {
			names = append(names, "preset:"+tg.preset.Name)
		}
	}
	// DeepSeek offers several models, so it stays even with a deepseek pool.
	want := "pool:deepseek pool:mine preset:deepseek preset:zai preset:kimi preset:openrouter preset:custom"
	if strings.Join(names, " ") != want {
		t.Fatalf("targets = %v, want %s", names, want)
	}
	// Z.ai has one model, so its preset is the zai pool once that exists.
	for _, tg := range buildVendorTargets([]agentcred.PoolSummary{{Name: "zai", Keys: 1}}) {
		if tg.kind == vendorTargetPreset && tg.preset.Name == "zai" {
			t.Fatal("a one-model preset whose pool exists should not be offered again")
		}
	}
}
