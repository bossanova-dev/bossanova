package tui

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/recoveryprompt"
	"github.com/recurser/boss/api/tui/ui"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type recoveryPromptFakeClient struct {
	routerClientFixture

	mu     sync.Mutex
	roster *pb.ListRosterDevicesResponse
	set    []byte
}

var _ recoveryprompt.Client = (*recoveryPromptFakeClient)(nil)

func (c *recoveryPromptFakeClient) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.roster, nil
}

func (c *recoveryPromptFakeClient) SetRecoveryKey(_ context.Context, r *pb.SetRecoveryKeyRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.set = append([]byte(nil), r.GetPublicKey()...)
	c.roster.HasRecoveryKey = true
	return nil
}

func newRecoveryPromptApp(t *testing.T, client *recoveryPromptFakeClient) App {
	t.Helper()
	a := NewApp(client, nil)
	a.width = 100
	a.height = 40
	a.home.Loading = false
	return a
}

// checkRecovery runs the startup recovery check and feeds its result back.
func checkRecovery(t *testing.T, a App) (App, tea.Cmd) {
	t.Helper()
	check := a.checkRecoveryPhraseCmd()
	if check == nil {
		t.Fatal("no recovery check was started")
	}
	model, cmd := a.Update(check())
	return model.(App), cmd
}

func updateApp(t *testing.T, a App, msg tea.Msg) (App, tea.Cmd) {
	t.Helper()
	model, cmd := a.Update(msg)
	return model.(App), cmd
}

func closeRecoveryPrompt(t *testing.T, a App, key tea.KeyPressMsg) App {
	t.Helper()
	a, cmd := updateApp(t, a, key)
	if cmd == nil {
		t.Fatal("closing the pop-up emitted no command")
	}
	closed, ok := cmd().(ui.RecoveryPromptClosedMsg)
	if !ok {
		t.Fatalf("close produced %T, want ui.RecoveryPromptClosedMsg", cmd())
	}
	a, _ = updateApp(t, a, closed)
	return a
}

func TestTUIRecoveryPromptSetsUpPhrase_DeviceRoster_AC301901(t *testing.T) {
	client := &recoveryPromptFakeClient{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
	a, _ := checkRecovery(t, newRecoveryPromptApp(t, client))
	if a.activeView != ui.ViewRecoveryPrompt {
		t.Fatalf("activeView = %v, want ViewRecoveryPrompt", a.activeView)
	}
	if got := ansi.Strip(a.View().Content); !strings.Contains(got, "Set up a recovery phrase") || !strings.Contains(got, "Later") {
		t.Fatalf("offer missing:\n%s", got)
	}

	a, _ = updateApp(t, a, tea.KeyPressMsg{Code: tea.KeyEnter})
	shown := ansi.Strip(a.View().Content)
	var phrase string
	for line := range strings.SplitSeq(shown, "\n") {
		if fields := strings.Fields(strings.Trim(line, "│ ")); len(fields) == 14 {
			phrase = strings.Join(fields, " ")
		}
	}
	seed, err := core.DecodeRecoveryPhrase(phrase)
	if err != nil {
		t.Fatalf("no valid phrase on screen (%v):\n%s", err, shown)
	}
	if !a.recoveryPrompt.TextEntryActive() {
		t.Fatal("confirmation field is not focused")
	}

	groups := strings.Fields(phrase)
	a, _ = updateApp(t, a, tea.PasteMsg{Content: "WRONG"})
	a, _ = updateApp(t, a, tea.KeyPressMsg{Code: tea.KeyEnter})
	if client.set != nil || !strings.Contains(ansi.Strip(a.View().Content), "not the last group") {
		t.Fatal("a wrong confirmation was accepted")
	}
	for range len("WRONG") {
		a, _ = updateApp(t, a, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	a, _ = updateApp(t, a, tea.PasteMsg{Content: groups[len(groups)-1]})
	a, install := updateApp(t, a, tea.KeyPressMsg{Code: tea.KeyEnter})
	if install == nil {
		t.Fatal("confirming did not install the key")
	}
	a, _ = updateApp(t, a, install())
	want := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if !bytes.Equal(client.set, want) {
		t.Fatal("installed key does not match the phrase shown")
	}
	if got := ansi.Strip(a.View().Content); !strings.Contains(got, "Recovery phrase set.") || strings.Contains(got, phrase) {
		t.Fatalf("done screen wrong or still shows the phrase:\n%s", got)
	}
	a = closeRecoveryPrompt(t, a, tea.KeyPressMsg{Code: tea.KeyEnter})
	if a.activeView != ui.ViewHome {
		t.Fatalf("activeView after close = %v, want ViewHome", a.activeView)
	}
	// The next start finds the key and stays quiet.
	next, _ := checkRecovery(t, newRecoveryPromptApp(t, client))
	if next.activeView != ui.ViewHome {
		t.Fatalf("prompt reopened after the phrase was set: %v", next.activeView)
	}
}

func TestTUIRecoveryPromptLaterReturnsNextRun_DeviceRoster_AC301901(t *testing.T) {
	client := &recoveryPromptFakeClient{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEsc}, {Code: tea.KeyRight}} {
		a, _ := checkRecovery(t, newRecoveryPromptApp(t, client))
		if a.activeView != ui.ViewRecoveryPrompt {
			t.Fatalf("activeView = %v, want ViewRecoveryPrompt", a.activeView)
		}
		if key.Code == tea.KeyRight {
			a, _ = updateApp(t, a, key)
			key = tea.KeyPressMsg{Code: tea.KeyEnter}
		}
		a = closeRecoveryPrompt(t, a, key)
		if a.activeView != ui.ViewHome || client.set != nil {
			t.Fatalf("Later did not skip: view=%v set=%v", a.activeView, client.set)
		}
		if a.checkRecoveryPhraseCmd() != nil {
			t.Fatal("the prompt would reopen in the same run")
		}
	}
}

func TestTUIRecoveryPromptHidden_DeviceRoster_AC301901(t *testing.T) {
	for name, roster := range map[string]*pb.ListRosterDevicesResponse{
		"key set":    {MembershipStatus: "member", HasRecoveryKey: true},
		"not member": {MembershipStatus: "not-member"},
	} {
		a, _ := checkRecovery(t, newRecoveryPromptApp(t, &recoveryPromptFakeClient{roster: roster}))
		if a.activeView != ui.ViewHome {
			t.Fatalf("%s: activeView = %v, want ViewHome", name, a.activeView)
		}
	}
}

func TestTUIRecoveryPromptWaitsForBusyScreen(t *testing.T) {
	client := &recoveryPromptFakeClient{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
	a := newRecoveryPromptApp(t, client)
	a.activeView = ui.ViewAttach
	a, retry := checkRecovery(t, a)
	if a.activeView != ui.ViewAttach || retry == nil {
		t.Fatalf("opened over an attached terminal or did not retry: view=%v", a.activeView)
	}
	a.activeView = ui.ViewHome
	a, _ = updateApp(t, a, recoveryPromptRetryMsg{})
	if a.activeView != ui.ViewRecoveryPrompt {
		t.Fatalf("retry did not open the prompt: %v", a.activeView)
	}
}
