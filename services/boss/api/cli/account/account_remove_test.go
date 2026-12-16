package account

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type accountRemoveStub struct {
	accounts    []*pb.AgentAccount
	listErr     error
	listCalls   int
	removeCalls int
	gotID       string
	gotScope    pb.SyncedAgentAccountRemovalScope
	removeErr   error
}

func (s *accountRemoveStub) ListAgentAccounts(_ context.Context, _ string, _ bool) ([]*pb.AgentAccount, error) {
	s.listCalls++
	return s.accounts, s.listErr
}

func (s *accountRemoveStub) RemoveAgentAccount(_ context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error {
	s.removeCalls++
	s.gotID = id
	s.gotScope = scope
	return s.removeErr
}

func findRemoveSubcommand(t *testing.T) *cobra.Command {
	t.Helper()
	acct := New(nil, nil, nil, nil, nil)
	for _, c := range acct.Commands() {
		if c.Name() == "remove" {
			return c
		}
	}
	t.Fatalf("account command has no `remove` subcommand")
	return nil
}

func TestAccountRemoveScope_Accounts_AC304702(t *testing.T) {
	syncedAccounts := []*pb.AgentAccount{
		{Id: "acct-sync", Provider: "claude", Label: "work", SyncedAgentAccountId: "sync-1"},
		{Id: "acct-local", Provider: "claude", Label: "local"},
	}

	t.Run("command shape exposes mutually exclusive scope flags", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		for _, name := range []string{"this-machine", "everywhere"} {
			if rm.Flags().Lookup(name) == nil {
				t.Errorf("expected --%s flag on `account remove`", name)
			}
		}
		if err := rm.Args(rm, []string{"acct-1"}); err != nil {
			t.Errorf("expected one arg to be accepted, got %v", err)
		}
		if err := rm.Args(rm, nil); err == nil {
			t.Errorf("expected missing arg to be rejected")
		}
	})

	t.Run("synced account with --everywhere sends EVERYWHERE", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		var out bytes.Buffer
		rm.SetOut(&out)
		if err := rm.Flags().Set("everywhere", "true"); err != nil {
			t.Fatal(err)
		}
		stub := &accountRemoveStub{accounts: syncedAccounts}
		if err := accountRemove(rm, stub, "acct-sync", func() bool { return false }); err != nil {
			t.Fatalf("accountRemove: %v", err)
		}
		if stub.removeCalls != 1 || stub.gotID != "acct-sync" || stub.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE {
			t.Fatalf("got calls=%d id=%q scope=%v, want 1 acct-sync EVERYWHERE", stub.removeCalls, stub.gotID, stub.gotScope)
		}
		if got := strings.TrimSpace(out.String()); got != "Removed account acct-sync everywhere" {
			t.Errorf("output = %q, want %q", got, "Removed account acct-sync everywhere")
		}
	})

	t.Run("synced account with --this-machine sends THIS_DAEMON", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		var out bytes.Buffer
		rm.SetOut(&out)
		if err := rm.Flags().Set("this-machine", "true"); err != nil {
			t.Fatal(err)
		}
		stub := &accountRemoveStub{accounts: syncedAccounts}
		if err := accountRemove(rm, stub, "acct-sync", func() bool { return true }); err != nil {
			t.Fatalf("accountRemove: %v", err)
		}
		if stub.removeCalls != 1 || stub.gotID != "acct-sync" || stub.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON {
			t.Fatalf("got calls=%d id=%q scope=%v, want 1 acct-sync THIS_DAEMON", stub.removeCalls, stub.gotID, stub.gotScope)
		}
		if got := strings.TrimSpace(out.String()); got != "Removed account acct-sync from this machine" {
			t.Errorf("output = %q, want %q", got, "Removed account acct-sync from this machine")
		}
	})

	t.Run("both --this-machine and --everywhere returns usage error without calling client", func(t *testing.T) {
		factoryCalls := 0
		cmd := New(func(*cobra.Command) (Client, error) {
			factoryCalls++
			return nil, errors.New("should not dial")
		}, nil, nil, nil, nil)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"remove", "--this-machine", "--everywhere", "acct-sync"})
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("expected error when both --this-machine and --everywhere are set")
		}
		if !strings.Contains(err.Error(), "--this-machine") || !strings.Contains(err.Error(), "--everywhere") {
			t.Errorf("error %q should name both flags", err.Error())
		}
		if factoryCalls != 0 {
			t.Errorf("client factory called %d times, want 0", factoryCalls)
		}

		rm := findRemoveSubcommand(t)
		if err := rm.Flags().Set("this-machine", "true"); err != nil {
			t.Fatal(err)
		}
		if err := rm.Flags().Set("everywhere", "true"); err != nil {
			t.Fatal(err)
		}
		stub := &accountRemoveStub{accounts: syncedAccounts}
		if err := accountRemove(rm, stub, "acct-sync", func() bool { return false }); err == nil {
			t.Fatalf("accountRemove should also reject both flags")
		}
		if stub.listCalls != 0 || stub.removeCalls != 0 {
			t.Errorf("client called: list=%d remove=%d, want 0/0", stub.listCalls, stub.removeCalls)
		}
	})

	t.Run("synced account with no flag off a terminal defaults to this machine with explanatory line", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		var out bytes.Buffer
		rm.SetOut(&out)
		stub := &accountRemoveStub{accounts: syncedAccounts}
		if err := accountRemove(rm, stub, "acct-sync", func() bool { return false }); err != nil {
			t.Fatalf("accountRemove: %v", err)
		}
		if stub.removeCalls != 1 || stub.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON {
			t.Fatalf("got calls=%d scope=%v, want 1 THIS_DAEMON", stub.removeCalls, stub.gotScope)
		}
		want := "Removed account acct-sync from this machine; it stays on your other daemons (use --everywhere to delete it from Bossanova Cloud)"
		if got := strings.TrimSpace(out.String()); got != want {
			t.Errorf("output = %q\nwant     %q", got, want)
		}
	})

	t.Run("synced account with no flag on a terminal prompts and handles each choice", func(t *testing.T) {
		cases := []struct {
			name      string
			input     string
			wantCalls int
			wantScope pb.SyncedAgentAccountRemovalScope
			wantLine  string
		}{
			{
				name:      "t chooses this machine",
				input:     "t\n",
				wantCalls: 1,
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
				wantLine:  "Removed account acct-sync from this machine",
			},
			{
				name:      "1 chooses this machine",
				input:     "1\n",
				wantCalls: 1,
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
				wantLine:  "Removed account acct-sync from this machine",
			},
			{
				name:      "e chooses everywhere",
				input:     "e\n",
				wantCalls: 1,
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
				wantLine:  "Removed account acct-sync everywhere",
			},
			{
				name:      "2 chooses everywhere",
				input:     "2\n",
				wantCalls: 1,
				wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
				wantLine:  "Removed account acct-sync everywhere",
			},
			{
				name:      "n cancels without RPC",
				input:     "n\n",
				wantCalls: 0,
				wantLine:  "Cancelled.",
			},
			{
				name:      "empty EOF cancels without RPC",
				input:     "",
				wantCalls: 0,
				wantLine:  "Cancelled.",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rm := findRemoveSubcommand(t)
				var out bytes.Buffer
				rm.SetOut(&out)
				rm.SetIn(strings.NewReader(tc.input))
				stub := &accountRemoveStub{accounts: syncedAccounts}
				if err := accountRemove(rm, stub, "acct-sync", func() bool { return true }); err != nil {
					t.Fatalf("accountRemove: %v", err)
				}
				if stub.removeCalls != tc.wantCalls {
					t.Fatalf("removeCalls = %d, want %d", stub.removeCalls, tc.wantCalls)
				}
				if tc.wantCalls > 0 && stub.gotScope != tc.wantScope {
					t.Errorf("scope = %v, want %v", stub.gotScope, tc.wantScope)
				}
				got := out.String()
				if !strings.Contains(got, "This machine only") || !strings.Contains(got, "Everywhere") {
					t.Errorf("prompt missing both options:\n%s", got)
				}
				if !strings.Contains(got, tc.wantLine) {
					t.Errorf("output missing %q:\n%s", tc.wantLine, got)
				}
			})
		}
	})

	t.Run("unsynced account accepts and ignores scope flags and sends UNSPECIFIED", func(t *testing.T) {
		for _, flag := range []string{"", "this-machine", "everywhere"} {
			name := flag
			if name == "" {
				name = "no-flag"
			}
			t.Run(name, func(t *testing.T) {
				rm := findRemoveSubcommand(t)
				var out bytes.Buffer
				rm.SetOut(&out)
				if flag != "" {
					if err := rm.Flags().Set(flag, "true"); err != nil {
						t.Fatal(err)
					}
				}
				stub := &accountRemoveStub{accounts: syncedAccounts}
				if err := accountRemove(rm, stub, "acct-local", func() bool { return true }); err != nil {
					t.Fatalf("accountRemove: %v", err)
				}
				if stub.removeCalls != 1 || stub.gotID != "acct-local" || stub.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
					t.Fatalf("got calls=%d id=%q scope=%v, want 1 acct-local UNSPECIFIED", stub.removeCalls, stub.gotID, stub.gotScope)
				}
				if got := strings.TrimSpace(out.String()); got != "Removed account acct-local" {
					t.Errorf("output = %q, want %q", got, "Removed account acct-local")
				}
			})
		}
	})

	t.Run("list lookup failure refuses without flag and proceeds with explicit flag", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		rm.SetOut(&bytes.Buffer{})
		stub := &accountRemoveStub{listErr: errors.New("daemon unavailable")}
		if err := accountRemove(rm, stub, "acct-sync", func() bool { return false }); err == nil {
			t.Fatalf("expected error when ListAgentAccounts fails and no flag is set")
		}
		if stub.removeCalls != 0 {
			t.Errorf("RemoveAgentAccount should not be called when list fails without explicit flag")
		}

		rm2 := findRemoveSubcommand(t)
		var out bytes.Buffer
		rm2.SetOut(&out)
		if err := rm2.Flags().Set("everywhere", "true"); err != nil {
			t.Fatal(err)
		}
		stub2 := &accountRemoveStub{listErr: errors.New("daemon unavailable")}
		if err := accountRemove(rm2, stub2, "acct-sync", func() bool { return false }); err != nil {
			t.Fatalf("accountRemove with explicit flag: %v", err)
		}
		if stub2.removeCalls != 1 || stub2.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE {
			t.Fatalf("got calls=%d scope=%v, want 1 EVERYWHERE", stub2.removeCalls, stub2.gotScope)
		}
		if got := strings.TrimSpace(out.String()); got != "Removed account acct-sync everywhere" {
			t.Errorf("output = %q, want %q", got, "Removed account acct-sync everywhere")
		}
	})

	t.Run("missing id forwards to daemon RemoveAgentAccount so not-found error surfaces", func(t *testing.T) {
		rm := findRemoveSubcommand(t)
		rm.SetOut(&bytes.Buffer{})
		notFound := errors.New("account not found")
		stub := &accountRemoveStub{accounts: syncedAccounts, removeErr: notFound}
		err := accountRemove(rm, stub, "acct-missing", func() bool { return true })
		if !errors.Is(err, notFound) {
			t.Fatalf("err = %v, want wrapped %v", err, notFound)
		}
		if stub.removeCalls != 1 || stub.gotScope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
			t.Fatalf("got calls=%d scope=%v, want 1 UNSPECIFIED", stub.removeCalls, stub.gotScope)
		}
	})
}
