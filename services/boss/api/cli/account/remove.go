package account

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type accountRemover interface {
	ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error)
	RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error
}

func (g *group) runAccountRemove(cmd *cobra.Command, id string) error {
	if _, err := parseRemoveScopeFlags(cmd); err != nil {
		return err
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return accountRemove(cmd, c, id, func() bool {
		return term.IsTerminal(int(os.Stdin.Fd()))
	})
}

func parseRemoveScopeFlags(cmd *cobra.Command) (pb.SyncedAgentAccountRemovalScope, error) {
	thisMachine, _ := cmd.Flags().GetBool("this-machine")
	everywhere, _ := cmd.Flags().GetBool("everywhere")
	if thisMachine && everywhere {
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			errors.New("cannot use both --this-machine and --everywhere")
	}
	if thisMachine {
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON, nil
	}
	if everywhere {
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE, nil
	}
	return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED, nil
}

func accountRemove(cmd *cobra.Command, c accountRemover, id string, isTerminal func() bool) error {
	flagScope, err := parseRemoveScopeFlags(cmd)
	if err != nil {
		return err
	}

	target, found, listErr := findAccountForRemoval(cmd.Context(), c, id)
	if listErr != nil {
		if flagScope == pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
			return fmt.Errorf("list accounts: %w", listErr)
		}
		return execAccountRemove(cmd, c, id, flagScope, false)
	}
	if !found {
		return execAccountRemove(cmd, c, id, flagScope, false)
	}
	if target.GetSyncedAgentAccountId() == "" {
		return execAccountRemove(cmd, c, id, pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED, false)
	}

	scope := flagScope
	nonInteractiveDefault := false
	if scope == pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED {
		if isTerminal != nil && isTerminal() {
			chosen, cancelled, err := promptRemoveScope(cmd, id)
			if err != nil {
				return err
			}
			if cancelled {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cancelled.")
				return nil
			}
			scope = chosen
		} else {
			scope = pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON
			nonInteractiveDefault = true
		}
	}
	return execAccountRemove(cmd, c, id, scope, nonInteractiveDefault)
}

func findAccountForRemoval(ctx context.Context, c accountRemover, id string) (*pb.AgentAccount, bool, error) {
	accounts, err := c.ListAgentAccounts(ctx, "", false)
	if err != nil {
		return nil, false, err
	}
	for _, a := range accounts {
		if a.GetId() == id {
			return a, true, nil
		}
	}
	return nil, false, nil
}

func promptRemoveScope(cmd *cobra.Command, id string) (pb.SyncedAgentAccountRemovalScope, bool, error) {
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Account %s is synced across your daemons.\n", id)
	_, _ = fmt.Fprintln(out, "  [t] This machine only: the account stops syncing here.")
	_, _ = fmt.Fprintln(out, "  [e] Everywhere: deletes it from Bossanova Cloud and every daemon.")
	_, _ = fmt.Fprintln(out, "  [n] Cancel.")
	_, _ = fmt.Fprint(out, "Remove from [t]his machine, [e]verywhere, or [n]o/cancel? [n] ")

	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED, false, fmt.Errorf("read removal scope: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "t", "1", "this", "this-machine", "this_machine", "this machine":
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON, false, nil
	case "e", "2", "everywhere":
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE, false, nil
	default:
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED, true, nil
	}
}

func execAccountRemove(cmd *cobra.Command, c accountRemover, id string, scope pb.SyncedAgentAccountRemovalScope, nonInteractiveDefault bool) error {
	if err := c.RemoveAgentAccount(cmd.Context(), id, scope); err != nil {
		return fmt.Errorf("remove account: %w", err)
	}
	out := cmd.OutOrStdout()
	switch {
	case nonInteractiveDefault:
		_, _ = fmt.Fprintf(out, "Removed account %s from this machine; it stays on your other daemons (use --everywhere to delete it from Bossanova Cloud)\n", id)
	case scope == pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON:
		_, _ = fmt.Fprintf(out, "Removed account %s from this machine\n", id)
	case scope == pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE:
		_, _ = fmt.Fprintf(out, "Removed account %s everywhere\n", id)
	default:
		_, _ = fmt.Fprintf(out, "Removed account %s\n", id)
	}
	return nil
}
