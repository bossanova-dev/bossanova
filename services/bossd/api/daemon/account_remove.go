package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

const (
	syncedAccountRemovalUnavailableMessage = "could not reach Bossanova Cloud to stop this account syncing back; nothing was removed — retry when connected"
	syncedAccountRemovalAuthMessage        = "daemon session was rejected by Bossanova Cloud; nothing was removed — sign in again or retry once reconnected"
)

func resolveSyncedRemovalScope(scope pb.SyncedAgentAccountRemovalScope) (pb.SyncedAgentAccountRemovalScope, error) {
	switch scope {
	case pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
		pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON:
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON, nil
	case pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE:
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE, nil
	default:
		return pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown removal scope: %d", scope))
	}
}

func (s *Server) RemoveAgentAccount(ctx context.Context, req *connect.Request[pb.RemoveAgentAccountRequest]) (*connect.Response[pb.RemoveAgentAccountResponse], error) {
	id := strings.TrimSpace(req.Msg.Id)
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	scope, err := resolveSyncedRemovalScope(req.Msg.GetScope())
	if err != nil {
		return nil, err
	}
	// Fail closed when the credential plane is unconfigured, matching AddAgentAccount
	// and TestAgentAccount. Deleting the row without the ability to purge the keyring
	// would break the no-orphaned-secret invariant below.
	if s.accountCreds == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("account credential store not configured"))
	}
	// Resolve the account first: the materialization purge is provider-scoped, so
	// the provider has to be read while the row still exists. This also moves the
	// unknown-id NotFound ahead of the deletes (it used to come from
	// s.accounts.Delete); the observable gRPC code is unchanged.
	account, err := s.accounts.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
	}
	if account.SyncedAgentAccountID != "" && s.syncedAccountRemover != nil {
		if err := s.removeSyncedAccountUpstream(ctx, account, scope); err != nil {
			return nil, err
		}
	}
	if err := s.purgeLocalAgentAccount(ctx, account); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.RemoveAgentAccountResponse{}), nil
}

func (s *Server) removeSyncedAccountUpstream(ctx context.Context, account *domain.AgentAccount, scope pb.SyncedAgentAccountRemovalScope) error {
	if s.authStateReporter != nil && s.authStateReporter.AuthState(ctx).NeedsLogin {
		s.logger.Warn().Str("account_id", account.ID).Str("synced_account_id", account.SyncedAgentAccountID).Msg("daemon needs login; leaving synced agent account intact")
		return connect.NewError(connect.CodeUnavailable, errors.New(syncedAccountRemovalAuthMessage))
	}
	err := s.syncedAccountRemover.RemoveSyncedAgentAccount(ctx, account.SyncedAgentAccountID, scope)
	if err == nil {
		return nil
	}
	code := connect.CodeOf(err)
	if code == connect.CodeNotFound {
		return nil
	}
	if code == connect.CodeUnauthenticated {
		s.logger.Warn().Err(err).Str("account_id", account.ID).Str("synced_account_id", account.SyncedAgentAccountID).Msg("remove synced agent account unauthenticated; leaving local account intact")
		return connect.NewError(connect.CodeUnavailable, errors.New(syncedAccountRemovalAuthMessage))
	}
	s.logger.Warn().Err(err).Str("account_id", account.ID).Str("synced_account_id", account.SyncedAgentAccountID).Msg("remove synced agent account upstream failed")
	return connect.NewError(connect.CodeUnavailable, errors.New(syncedAccountRemovalUnavailableMessage))
}

func (s *Server) PurgeSyncedAgentAccount(ctx context.Context, localID, syncedID string) error {
	localID = strings.TrimSpace(localID)
	syncedID = strings.TrimSpace(syncedID)
	if localID == "" || syncedID == "" {
		return nil
	}
	account, err := s.accounts.Get(ctx, localID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
	}
	// A third-party profile account syncs like any other, so a removal bosso
	// relays purges it here too; otherwise its vendor key would outlive the
	// account on every daemon. The synced id still has to match the row.
	if account.SyncedAgentAccountID != syncedID {
		return nil
	}
	if s.accountCreds == nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("account credential store not configured"))
	}
	if err := s.purgeLocalAgentAccount(ctx, account); err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil
		}
		return err
	}
	return nil
}

// purgeLocalAgentAccount purges every local trace of an account, most-sensitive
// artifact first: the on-disk credential materialization, then the keyring
// credential, then the metadata row. A missing credential
// (domain.ErrCredentialNotFound) is tolerated — D9 accounts may never have
// stored a blob.
func (s *Server) purgeLocalAgentAccount(ctx context.Context, account *domain.AgentAccount) error {
	id := account.ID
	// Purge the on-disk materialization FIRST. The plaintext credential file is
	// the most sensitive artifact of the three, and it is the only one no later
	// step can clean up: a failure here aborts the removal with the row still
	// intact, so the whole operation stays retryable. Swallowing the error would
	// strand exactly the plaintext secret this ordering exists to remove. The
	// capability is provider-aware and no-ops for providers that materialize
	// nothing; nil (unwired) leaves the tree alone, as before. The error carries
	// path components only — never credential bytes.
	if s.accountMaterializations != nil {
		if err := s.accountMaterializations.RemoveMaterialization(ctx, string(account.Provider), id); err != nil {
			return connect.NewError(connect.CodeInternal, fmt.Errorf("purge account materialization: %w", err))
		}
	}
	// Then the credential, still BEFORE the metadata row. If the row were deleted
	// first and the keyring delete then failed, the secret would be stranded (the
	// CLI resolves the now-absent account to CodeNotFound on retry).
	// Credential-before-row keeps the "no orphaned secret" invariant and leaves
	// removal retryable on a transient keyring error — a missing credential (D9
	// accounts) is tolerated.
	if err := s.accountCreds.Delete(id); err != nil && !errors.Is(err, domain.ErrCredentialNotFound) {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("delete account credential: %w", err))
	}
	if err := s.accounts.Delete(ctx, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return connect.NewError(connect.CodeInternal, fmt.Errorf("delete account: %w", err))
	}
	s.profileHolds.Clear(id)
	s.publishAgentAccountsChanged()
	return nil
}
