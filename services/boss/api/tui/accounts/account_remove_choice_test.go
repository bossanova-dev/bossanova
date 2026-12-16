package accounts

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func syncedAccountFixture() *pb.AgentAccount {
	return &pb.AgentAccount{
		Id:                   "acc-synced",
		Provider:             "claude",
		Label:                "Claude Synced",
		Status:               "active",
		Health:               "ok",
		SyncedAgentAccountId: "sync-acct-1",
	}
}

func unsyncedAccountFixture() *pb.AgentAccount {
	return &pb.AgentAccount{
		Id:       "acc-local",
		Provider: "claude",
		Label:    "Claude Local",
		Status:   "active",
		Health:   "ok",
	}
}

func TestAccountRemoveChoice_Accounts_AC304701(t *testing.T) {
	t.Run("list synced choices send matching scopes", func(t *testing.T) {
		cases := []struct {
			name      string
			key       tea.KeyPressMsg
			wantScope pb.SyncedAgentAccountRemovalScope
		}{
			{
				name:      "t sends THIS_DAEMON",
				key:       keyPress('t'),
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			},
			{
				name:      "T sends THIS_DAEMON",
				key:       keyPress('T'),
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			},
			{
				name:      "e sends EVERYWHERE",
				key:       keyPress('e'),
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			},
			{
				name:      "E sends EVERYWHERE",
				key:       keyPress('E'),
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				stub := &accountsStub{
					accounts: []*pb.AgentAccount{syncedAccountFixture()},
					sessions: []*pb.Session{boundSession("s1", "acc-synced")},
				}
				m := seedAccountsListWithSessions(t, stub)

				updated, cmd := m.Update(keyPress('d'))
				am := updated.(AgentAccountsListModel)
				if !am.choice.Active {
					t.Fatal("d on a synced account must open the three-way choice prompt")
				}
				if am.confirm.Active {
					t.Fatal("d on a synced account must not open the yes/no confirm")
				}
				if !am.ConfirmActive() {
					t.Fatal("ConfirmActive() must report true while the remove choice prompt is active")
				}
				if cmd != nil {
					t.Fatal("opening the choice prompt must not fire an RPC")
				}

				content := flattenPrompt(am.View().Content)
				for _, want := range []string{
					`Remove account "Claude Synced"?`,
					"1 running chat is bound to this account",
					"This machine only: the account stops syncing here. Everywhere: deletes it from Bossanova Cloud and every daemon.",
					"[t] this machine",
					"[e] everywhere",
					"[n/esc] cancel",
				} {
					if !strings.Contains(content, want) {
						t.Fatalf("synced choice prompt missing %q\n%s", want, content)
					}
				}

				updated, cmd = am.Update(keyPress('d'))
				am = updated.(AgentAccountsListModel)
				if !am.choice.Active || cmd != nil {
					t.Fatal("unrelated key while choice prompt is active must stay active with no cmd")
				}

				updated, cmd = am.Update(tc.key)
				am = updated.(AgentAccountsListModel)
				if am.choice.Active {
					t.Fatal("selecting a choice must close the choice prompt")
				}
				if !am.removing["acc-synced"] {
					t.Fatal("selecting a removal scope must mark the row as removing")
				}
				msg := runCmd(cmd)
				if _, ok := msg.(AgentAccountRemovedMsg); !ok {
					t.Fatalf("choice cmd returned %T, want AgentAccountRemovedMsg", msg)
				}
				if len(stub.removeIDs) != 1 || stub.removeIDs[0] != "acc-synced" {
					t.Fatalf("RemoveAgentAccount ids = %v, want [acc-synced]", stub.removeIDs)
				}
				if len(stub.removeScopes) != 1 || stub.removeScopes[0] != tc.wantScope {
					t.Fatalf("RemoveAgentAccount scopes = %v, want [%v]", stub.removeScopes, tc.wantScope)
				}

				updated, cmd = am.Update(keyPress('d'))
				am = updated.(AgentAccountsListModel)
				if am.choice.Active || cmd != nil {
					t.Fatal("second d while removing is in flight must be a no-op")
				}
			})
		}
	})

	t.Run("list synced cancel fires no RPC", func(t *testing.T) {
		for _, cancelKey := range []tea.KeyPressMsg{keyPress('n'), keyPress('N'), {Code: tea.KeyEsc}} {
			stub := &accountsStub{accounts: []*pb.AgentAccount{syncedAccountFixture()}}
			m := seedAccountsListWithSessions(t, stub)

			updated, _ := m.Update(keyPress('d'))
			am := updated.(AgentAccountsListModel)
			if !am.choice.Active {
				t.Fatal("d on synced account must open choice prompt")
			}

			updated, cmd := am.Update(cancelKey)
			am = updated.(AgentAccountsListModel)
			if am.choice.Active || am.ConfirmActive() {
				t.Fatalf("cancel key %q must close choice prompt", cancelKey.String())
			}
			if am.Cancelled() {
				t.Fatalf("cancel key %q must dismiss prompt, not exit view", cancelKey.String())
			}
			if cmd != nil {
				t.Fatalf("cancel key %q must not emit a command", cancelKey.String())
			}
			if am.removing["acc-synced"] || len(stub.removeIDs) != 0 {
				t.Fatalf("cancel key %q must not remove: removing=%v ids=%v", cancelKey.String(), am.removing, stub.removeIDs)
			}
		}
	})

	t.Run("list unsynced keeps yes/no confirm and sends UNSPECIFIED", func(t *testing.T) {
		stub := &accountsStub{accounts: []*pb.AgentAccount{unsyncedAccountFixture()}}
		m := seedAccountsListWithSessions(t, stub)

		updated, cmd := m.Update(keyPress('d'))
		am := updated.(AgentAccountsListModel)
		if !am.confirm.Active || am.choice.Active {
			t.Fatalf("unsynced d: confirm.Active=%v choice.Active=%v, want true/false", am.confirm.Active, am.choice.Active)
		}
		if cmd != nil {
			t.Fatal("opening confirm must not fire RPC")
		}
		content := flattenPrompt(am.View().Content)
		if !strings.Contains(content, "[y/enter] confirm [n/esc] cancel") {
			t.Fatalf("unsynced confirm footer missing yes/no bar\n%s", content)
		}
		if strings.Contains(content, "This machine only:") {
			t.Fatalf("unsynced confirm must not show synced scope copy\n%s", content)
		}

		updated, cmd = am.Update(keyPress('y'))
		am = updated.(AgentAccountsListModel)
		_ = runCmd(cmd)
		if len(stub.removeIDs) != 1 || stub.removeIDs[0] != "acc-local" {
			t.Fatalf("RemoveAgentAccount ids = %v, want [acc-local]", stub.removeIDs)
		}
		if len(stub.removeScopes) != 1 || stub.removeScopes[0] != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
			t.Fatalf("unsynced RemoveAgentAccount scopes = %v, want [UNSPECIFIED]", stub.removeScopes)
		}
	})

	t.Run("list synced unknown sessions degrades to generic warning", func(t *testing.T) {
		stub := &accountsStub{
			accounts:    []*pb.AgentAccount{syncedAccountFixture()},
			sessionsErr: errors.New("sessions unavailable"),
		}
		m := seedAccountsListWithSessions(t, stub)
		updated, _ := m.Update(keyPress('d'))
		content := flattenPrompt(updated.(AgentAccountsListModel).View().Content)
		if !strings.Contains(content, "Running chats bound to this account may continue or fail") {
			t.Fatalf("synced prompt with unknown sessions missing generic warning\n%s", content)
		}
		if !strings.Contains(content, "This machine only: the account stops syncing here.") {
			t.Fatalf("synced prompt missing scope explanation\n%s", content)
		}
	})

	t.Run("edit synced choices and cancel", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			key       tea.KeyPressMsg
			wantScope pb.SyncedAgentAccountRemovalScope
		}{
			{"this machine", keyPress('t'), pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON},
			{"everywhere", keyPress('e'), pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stub := &accountsStub{}
				m := NewAgentAccountEditModel(stub, context.Background(), syncedAccountFixture())

				updated, cmd := m.Update(keyPress('d'))
				em := updated.(AgentAccountEditModel)
				if !em.choice.Active || em.confirm.Active {
					t.Fatalf("edit synced d: choice.Active=%v confirm.Active=%v, want true/false", em.choice.Active, em.confirm.Active)
				}
				if cmd != nil {
					t.Fatal("opening edit choice must not fire RPC")
				}
				content := flattenPrompt(em.View().Content)
				for _, want := range []string{
					`Remove account "Claude Synced"?`,
					"This machine only: the account stops syncing here. Everywhere: deletes it from Bossanova Cloud and every daemon.",
					"[t] this machine",
					"[e] everywhere",
					"[n/esc] cancel",
				} {
					if !strings.Contains(content, want) {
						t.Fatalf("edit synced choice prompt missing %q\n%s", want, content)
					}
				}

				updated, cmd = em.Update(tc.key)
				em = updated.(AgentAccountEditModel)
				msg := runCmd(cmd)
				if len(stub.removeIDs) != 1 || stub.removeIDs[0] != "acc-synced" {
					t.Fatalf("edit RemoveAgentAccount ids = %v, want [acc-synced]", stub.removeIDs)
				}
				if len(stub.removeScopes) != 1 || stub.removeScopes[0] != tc.wantScope {
					t.Fatalf("edit RemoveAgentAccount scopes = %v, want [%v]", stub.removeScopes, tc.wantScope)
				}
				updated, _ = em.Update(msg)
				if !updated.(AgentAccountEditModel).Cancelled() {
					t.Fatal("successful remove from edit must pop back (Cancelled()==true)")
				}
			})
		}

		for _, cancelKey := range []tea.KeyPressMsg{keyPress('n'), {Code: tea.KeyEsc}} {
			stub := &accountsStub{}
			m := NewAgentAccountEditModel(stub, context.Background(), syncedAccountFixture())
			updated, _ := m.Update(keyPress('d'))
			updated, cmd := updated.(AgentAccountEditModel).Update(cancelKey)
			em := updated.(AgentAccountEditModel)
			if em.choice.Active || em.Cancelled() || cmd != nil || len(stub.removeIDs) != 0 {
				t.Fatalf("edit cancel %q left invalid state: choice=%v cancelled=%v cmd=%v ids=%v",
					cancelKey.String(), em.choice.Active, em.Cancelled(), cmd != nil, stub.removeIDs)
			}
		}

		stub := &accountsStub{}
		m := NewAgentAccountEditModel(stub, context.Background(), syncedAccountFixture())
		updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		updated, _ = updated.(AgentAccountEditModel).Update(keyPress('d'))
		if updated.(AgentAccountEditModel).choice.Active {
			t.Fatal("d while editing a text field must not open choice prompt")
		}
	})

	t.Run("edit unsynced keeps yes/no confirm and sends UNSPECIFIED", func(t *testing.T) {
		stub := &accountsStub{}
		m := NewAgentAccountEditModel(stub, context.Background(), unsyncedAccountFixture())
		updated, _ := m.Update(keyPress('d'))
		em := updated.(AgentAccountEditModel)
		if !em.confirm.Active || em.choice.Active {
			t.Fatalf("edit unsynced d: confirm.Active=%v choice.Active=%v, want true/false", em.confirm.Active, em.choice.Active)
		}
		_, cmd := em.Update(keyPress('y'))
		_ = runCmd(cmd)
		if len(stub.removeScopes) != 1 || stub.removeScopes[0] != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
			t.Fatalf("edit unsynced scopes = %v, want [UNSPECIFIED]", stub.removeScopes)
		}
	})
}

func TestAccountRemoveChoice_RenderedPrompt(t *testing.T) {
	stub := &accountsStub{
		accounts: []*pb.AgentAccount{syncedAccountFixture()},
		sessions: []*pb.Session{boundSession("s1", "acc-synced")},
	}
	m := seedAccountsListWithSessions(t, stub)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m = updated.(AgentAccountsListModel)
	updated, _ = m.Update(keyPress('d'))
	m = updated.(AgentAccountsListModel)

	raw := m.View().Content
	em := vt.NewEmulator(120, 24)
	if _, err := em.Write([]byte(strings.ReplaceAll(raw, "\n", "\r\n"))); err != nil {
		t.Fatalf("vt write: %v", err)
	}
	screen := em.String()
	t.Logf("rendered 120x24 synced removal prompt:\n%s", screen)

	flat := flattenPrompt(screen)
	for _, want := range []string{
		"Claude Synced",
		`Remove account "Claude Synced"?`,
		"1 running chat is bound to this account",
		"This machine only: the account stops syncing here. Everywhere: deletes it from Bossanova Cloud and every daemon.",
		"[t] this machine",
		"[e] everywhere",
		"[n/esc] cancel",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("VT screen missing %q:\n%s", want, screen)
		}
	}

	stripped := ansi.Strip(raw)
	if strings.Contains(stripped, "\n\n\n") {
		t.Fatalf("rendered prompt contains a double blank line:\n%s", stripped)
	}

	for _, width := range []int{40, 80, 120} {
		wUpdated, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		wm := wUpdated.(AgentAccountsListModel)
		footer := wm.choice.Footer(wm.width)
		for _, line := range strings.Split(footer, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: footer line width = %d > %d: %q", width, got, width, line)
			}
		}
	}
}
