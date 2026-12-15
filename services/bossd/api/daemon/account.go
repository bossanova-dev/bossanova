package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// liveSmokeUnavailableDetail is recorded as last_test_error and returned as the
// TestAgentAccount detail when no AgentAccountSmokeRunner is wired.
const liveSmokeUnavailableDetail = "provider verification unavailable"

// liveSmokeInconclusiveDetail is recorded when verification RAN but could not
// be attributed to the stored credential because it was replaced mid-run.
// Distinct from liveSmokeUnavailableDetail because the reasons differ — one
// means no runner, the other means a race — and reporting "unavailable" for a
// race would misdescribe a verification that actually executed.
const liveSmokeInconclusiveDetail = "provider verification inconclusive: credential changed during verification"

// usageProbeConcurrency bounds how many accounts a refresh=true ListAgentAccounts
// probes at once. The probes are independent — each loads its own credential
// and materializes into its own temp home (accountwiring.usageProbeCredentialEnv)
// before talking to a different provider account — so serializing them only
// ever cost wall clock. Sequentially a refresh costs the SUM of every probe and
// one Claude account on the common `claude setup-token` path can spend ~20s
// (two HTTP calls with a 10s client timeout each), so the total grew without
// bound as accounts were added and eventually outran bosso's
// accountsRefreshCommandDeadline — at which point the web account list drops
// the timed-out daemon's whole contribution and its rows vanish on Refresh
// instead of updating (BOS-655). Probing 8 at a time makes the refresh cost
// ceil(n/8) probes deep rather than n, so that 120s bound covers dozens of
// worst-case accounts, while the cap keeps one click from opening an unbounded
// burst of provider connections.
const usageProbeConcurrency = 8

// ListAgentAccounts returns registry accounts, optionally filtered by provider.
// Metadata only — credential blobs never cross the wire.
func (s *Server) ListAgentAccounts(ctx context.Context, req *connect.Request[pb.ListAgentAccountsRequest]) (*connect.Response[pb.ListAgentAccountsResponse], error) {
	var (
		accounts []*domain.AgentAccount
		err      error
	)
	if req.Msg.Provider != nil && strings.TrimSpace(*req.Msg.Provider) != "" {
		provider := strings.TrimSpace(*req.Msg.Provider)
		if !validAccountProvider(provider) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown provider: %s", provider))
		}
		accounts, err = s.accounts.ListByProvider(ctx, domain.AgentAccountProvider(provider))
	} else {
		accounts, err = s.accounts.List(ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list accounts: %w", err))
	}
	if req.Msg.GetRefresh() && s.usageProbe != nil {
		s.refreshUsageSnapshots(ctx, accounts)
		if req.Msg.Provider != nil && strings.TrimSpace(*req.Msg.Provider) != "" {
			accounts, err = s.accounts.ListByProvider(ctx, domain.AgentAccountProvider(strings.TrimSpace(*req.Msg.Provider)))
		} else {
			accounts, err = s.accounts.List(ctx)
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list accounts after refresh: %w", err))
		}
	}
	out := make([]*pb.AgentAccount, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, accountToProto(a, s.credentialDevices.Readiness()))
	}
	return connect.NewResponse(&pb.ListAgentAccountsResponse{
		Accounts:     out,
		HasRefreshed: req.Msg.GetRefresh(),
	}), nil
}

// refreshUsageSnapshots probes every listed account against its provider and
// records the result, at most usageProbeConcurrency probes at a time across the
// whole daemon, returning once this request's probes have all finished.
// ListAgentAccounts commands are dispatched independently, so a per-request
// semaphore would let concurrent tabs multiply provider traffic. Fail-soft,
// exactly as the sequential loop it replaces: a probe error is logged and the
// listing carries on with whatever usage the row already had. Scheduling stops
// early once ctx is done so a request whose deadline already expired stops
// spending provider calls.
func (s *Server) refreshUsageSnapshots(ctx context.Context, accounts []*domain.AgentAccount) {
	slots := s.sharedUsageProbeSlots()
	running := make([]<-chan struct{}, 0, len(accounts))
scheduling:
	for _, a := range accounts {
		if ctx.Err() != nil {
			break
		}
		// Acquiring a slot can block behind a slow probe. Keep cancellation in
		// that wait so a refresh deadline cannot schedule another account after
		// the probes already in flight drain their slots.
		select {
		case <-ctx.Done():
			break scheduling
		case slots <- struct{}{}:
		}
		// Both the cancellation and slot cases can become ready together. The
		// select may then acquire a slot despite cancellation, so release it
		// before scheduling a probe.
		if ctx.Err() != nil {
			<-slots
			break scheduling
		}
		running = append(running, safego.Go(s.logger, func() {
			defer func() { <-slots }()
			if err := s.usageProbe.RecordUsageProbe(ctx, a.ID); err != nil {
				s.logger.Warn().Err(err).Str("account_id", a.ID).Msg("ListAgentAccounts: usage refresh failed")
			}
		}))
	}
	for _, done := range running {
		<-done
	}
}

// sharedUsageProbeSlots lazily initializes the daemon-wide probe semaphore.
// Tests construct Server values directly, while production constructs them via
// New, so lazy initialization keeps both paths on the same shared bound.
func (s *Server) sharedUsageProbeSlots() chan struct{} {
	s.usageProbeSlotsOnce.Do(func() {
		s.usageProbeSlots = make(chan struct{}, usageProbeConcurrency)
	})
	return s.usageProbeSlots
}

// AddAgentAccount registers a new provider login. The credential blob is consumed
// straight into the keyring and never echoed back; the response carries account
// metadata only. If storing the credential fails the freshly-created row is
// rolled back so no metadata is left without a matching secret.
func (s *Server) AddAgentAccount(ctx context.Context, req *connect.Request[pb.AddAgentAccountRequest]) (*connect.Response[pb.AddAgentAccountResponse], error) {
	msg := req.Msg
	provider := strings.TrimSpace(msg.Provider)
	if provider == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider is required"))
	}
	if !validAccountProvider(provider) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown provider: %s", provider))
	}
	label := strings.TrimSpace(msg.Label)
	if label == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("label is required"))
	}
	if isReservedAccountLabel(label) {
		return nil, connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("label %q is reserved for the system-default account", account.UnmanagedLocalCredentialsLabel))
	}
	if len(msg.Credential) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("credential is required"))
	}
	if s.accountCreds == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("account credential store not configured"))
	}

	credential := normalizeCredentialBlobForSave(provider, msg.Credential)
	profile, err := parseUpstreamCredential(provider, credential)
	if err != nil {
		return nil, err
	}
	// The ping and identity derivation make network calls, so they run before
	// any account lock. A profile's key is checked before anything is stored.
	if profile != nil {
		if err := s.pingUpstream(ctx, profile); err != nil {
			return nil, err
		}
	}
	identity := s.deriveAccountIdentity(ctx, provider, label, credential)
	s.addAccountMu.Lock()
	defer s.addAccountMu.Unlock()

	if err := s.rejectDuplicateCredential(ctx, provider, credential, ""); err != nil {
		return nil, err
	}
	if err := s.checkUpstreamPool(ctx, profile, ""); err != nil {
		return nil, err
	}

	upstreamName, upstreamBaseURL := upstreamPool(profile)
	account, err := s.accounts.Create(ctx, domain.CreateAgentAccountParams{
		Provider:        domain.AgentAccountProvider(provider),
		Label:           label,
		Priority:        int(msg.Priority),
		UpstreamName:    upstreamName,
		UpstreamBaseURL: upstreamBaseURL,
	})
	if err != nil {
		if errors.Is(err, domain.ErrAgentAccountExists) {
			return nil, connect.NewError(connect.CodeAlreadyExists,
				fmt.Errorf("%s account with label %q already exists", provider, label))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create account: %w", err))
	}

	if err := s.accountCreds.Save(account.ID, credential); err != nil {
		// Roll back so we never keep metadata for an account whose credential
		// never landed in the keyring.
		if delErr := s.accounts.Delete(ctx, account.ID); delErr != nil {
			s.logger.Warn().Err(delErr).Str("account_id", account.ID).
				Msg("AddAgentAccount: rollback delete failed after credential save error")
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("save account credential: %w", err))
	}

	s.recordAccountIdentity(ctx, account, identity)
	s.publishAccountCredential(ctx, account)
	s.publishAgentAccountsChanged()
	return connect.NewResponse(&pb.AddAgentAccountResponse{Account: accountToProto(account, s.credentialDevices.Readiness())}), nil
}

func (s *Server) rejectDuplicateCredential(ctx context.Context, provider string, credential []byte, excludeAccountID string) error {
	accounts, err := s.accounts.ListByProvider(ctx, domain.AgentAccountProvider(provider))
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("list accounts for duplicate credential check: %w", err))
	}
	for _, acct := range accounts {
		if acct.ID == excludeAccountID {
			continue
		}
		stored, err := s.accountCreds.Load(acct.ID)
		if err != nil {
			if errors.Is(err, domain.ErrCredentialNotFound) {
				continue
			}
			return connect.NewError(connect.CodeInternal, fmt.Errorf("load account credential for duplicate check: %w", err))
		}
		if sameCredential(provider, stored, credential) {
			return connect.NewError(connect.CodeAlreadyExists,
				fmt.Errorf("%s account with this credential already exists as %q", provider, acct.Label))
		}
	}
	return nil
}

// RefreshAgentAccount replaces an existing account's stored credential in place.
// The credential is inbound-only and never appears in the response.
func (s *Server) RefreshAgentAccount(ctx context.Context, req *connect.Request[pb.RefreshAgentAccountRequest]) (*connect.Response[pb.RefreshAgentAccountResponse], error) {
	msg := req.Msg
	id := strings.TrimSpace(msg.GetId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	if len(msg.GetCredential()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("credential is required"))
	}
	account, err := s.accounts.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
	}
	if s.accountCreds == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("account credential store not configured"))
	}
	credential := normalizeCredentialBlobForSave(string(account.Provider), msg.GetCredential())
	profile, err := parseUpstreamCredential(string(account.Provider), credential)
	if err != nil {
		return nil, err
	}
	if err := checkSameUpstream(account, profile); err != nil {
		return nil, err
	}
	// The ping and identity derivation make network calls, so they run before
	// any account lock.
	if profile != nil {
		if err := s.pingUpstream(ctx, profile); err != nil {
			return nil, err
		}
	}
	identity := s.deriveAccountIdentity(ctx, string(account.Provider), account.Label, credential)
	s.addAccountMu.Lock()
	defer s.addAccountMu.Unlock()

	if err := s.rejectDuplicateCredential(ctx, string(account.Provider), credential, id); err != nil {
		return nil, err
	}
	if err := s.checkUpstreamPool(ctx, profile, id); err != nil {
		return nil, err
	}
	if err := s.saveRefreshedCredential(ctx, account, credential, identity); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("save account credential: %w", err))
	}
	// The credential just changed on disk, but any session that already failed
	// over to this account still holds a sticky swapped bearer for the OLD
	// secret in the failover proxy. Drop every sticky bearer now — after the
	// Save committed, before the optional TestAgentAccount live-smoke — so the next
	// request re-derives the bearer from the freshly-saved credential instead of
	// silently replaying the stale one. Dual-nil-safe (no-op without a proxy).
	s.lifecycle.ForgetAllProxyBearers()
	if msg.GetTestAfterSave() {
		testResp, err := s.TestAgentAccount(ctx, connect.NewRequest(&pb.TestAgentAccountRequest{Id: id}))
		if err != nil {
			s.deleteRefreshedCredentialOnNotFound(id, err)
			return nil, err
		}
		// Both details mean "no verdict about this credential": no runner ran,
		// or one ran against bytes that were replaced underneath it. Neither is
		// evidence the credential is bad, so neither may fail health.
		smokeIndeterminate := !testResp.Msg.GetLiveSmokeRan() &&
			(testResp.Msg.GetDetail() == liveSmokeUnavailableDetail ||
				testResp.Msg.GetDetail() == liveSmokeInconclusiveDetail)
		if testResp.Msg.GetAccount().GetLastTestError() == "" || smokeIndeterminate {
			account, err := s.restoreAccountHealth(ctx, id)
			if err != nil {
				s.deleteRefreshedCredentialOnNotFound(id, err)
				return nil, err
			}
			testResp.Msg.Account = accountToProto(account, s.credentialDevices.Readiness())
		} else if !smokeIndeterminate {
			account, err := s.failAccountHealth(ctx, id)
			if err != nil {
				s.deleteRefreshedCredentialOnNotFound(id, err)
				return nil, err
			}
			testResp.Msg.Account = accountToProto(account, s.credentialDevices.Readiness())
		}
		s.publishAccountCredential(ctx, account)
		s.publishAgentAccountsChanged()
		return connect.NewResponse(&pb.RefreshAgentAccountResponse{
			Account:      testResp.Msg.GetAccount(),
			LiveSmokeRan: testResp.Msg.GetLiveSmokeRan(),
			Detail:       testResp.Msg.GetDetail(),
		}), nil
	}
	account, err = s.restoreAccountHealth(ctx, id)
	if err != nil {
		s.deleteRefreshedCredentialOnNotFound(id, err)
		return nil, err
	}
	s.publishAccountCredential(ctx, account)
	s.publishAgentAccountsChanged()
	return connect.NewResponse(&pb.RefreshAgentAccountResponse{
		Account: accountToProto(account, s.credentialDevices.Readiness()),
		Detail:  "credential refreshed",
	}), nil
}

// saveRefreshedCredential shares accountcred.Store's optional per-account lock
// with credmaterialize's load-merge-save reconciliation. The lock covers this
// whole write, so a materializer either reloads this explicit refresh before it
// merges or saves first and lets the explicit refresh win afterwards.
//
// It also withdraws the durable auth-check row inside that same critical
// section. The row describes the credential that was JUST replaced, so it now
// describes bytes that are no longer stored: left standing, an auth_invalid
// verdict benches the account in both selection tiers and refuses
// materialization (account.binding) until the next maintenance sweep — six
// hours or more, because an auth-invalid outcome records no retry deadline.
// Clearing it restores eligibility immediately and, with auth_checked_at NULL,
// makes the account due on the next tick.
//
// Both halves must be under the one lock, not merely ordered. The maintainer
// reads its baseline credential generation under this same lock
// (accountwiring.runVerification), so a concurrent verification either takes
// its baseline BEFORE the save — making it a verification of the old
// credential, which the maintainer's generation guard discards — or AFTER the
// clear, in which case its verdict describes the credential that is actually
// stored and must be allowed to stand. Clearing outside the lock leaves a
// window in between: a verification that baselines on the REPLACEMENT commits a
// legitimate auth_invalid verdict, and this clear then erases it, returning a
// credential known to be bad to rotation until the next sweep.
//
// The clear stays best-effort even here: the credential write has already
// committed inside the closure, so a clear failure must not fail the RPC.
// Nothing it reaches re-enters this lock — MarkAuthCheckCleared is a bare account-row
// UPDATE — which matters because the lock is not reentrant.
func (s *Server) saveRefreshedCredential(ctx context.Context, account *domain.AgentAccount, credential []byte, identity domain.AgentAccountIdentity) error {
	id := account.ID
	save := func() error {
		if err := s.accountCreds.Save(id, credential); err != nil {
			return err
		}
		s.recordAccountIdentity(ctx, account, identity)
		s.clearAuthCheckAfterRefresh(ctx, id)
		return nil
	}
	if locker, ok := s.accountCreds.(accountCredentialLocker); ok {
		if err := locker.WithCredentialLock(id, save); err != nil {
			return err
		}
	} else if err := save(); err != nil {
		return err
	}
	// Publication takes the sync lock and may install a remote conflict winner
	// under the credential lock. Release our lock before either can happen.
	s.publishAccountCredential(ctx, account)
	return nil
}

// clearAuthCheckAfterRefresh withdraws the durable credential-verification
// state belonging to a credential that has just been replaced.
//
// It is best-effort by design. The credential write has already committed at
// this point, so failing the RPC here would report failure for a refresh that
// actually succeeded and leave the caller with no way to retry the clear. A
// stale row costs eligibility until the next sweep re-verifies; a failed RPC
// would cost the credential. domain.ErrNotFound is the account-disappeared race and
// is handled by the caller's existing not-found cleanup, so it is not logged.
func (s *Server) clearAuthCheckAfterRefresh(ctx context.Context, id string) {
	clearer, ok := s.accounts.(authCheckClearer)
	if !ok {
		return
	}
	if err := clearer.MarkAuthCheckCleared(ctx, id); err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.logger.Warn().Err(err).Str("account_id", id).
			Msg("RefreshAgentAccount: could not clear stale credential-verification state")
	}
}

func (s *Server) deleteRefreshedCredentialOnNotFound(id string, err error) {
	if connect.CodeOf(err) != connect.CodeNotFound || s.accountCreds == nil {
		return
	}
	if delErr := s.accountCreds.Delete(id); delErr != nil && !errors.Is(delErr, domain.ErrCredentialNotFound) {
		s.logger.Warn().Err(delErr).Str("account_id", id).
			Msg("RefreshAgentAccount: credential cleanup failed after account disappeared")
	}
}

func (s *Server) restoreAccountHealth(ctx context.Context, id string) (*domain.AgentAccount, error) {
	healthy := domain.AgentAccountHealthOK
	account, err := s.accounts.Update(ctx, id, domain.UpdateAgentAccountParams{Health: &healthy})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("restore account health: %w", err))
	}
	return account, nil
}

func (s *Server) failAccountHealth(ctx context.Context, id string) (*domain.AgentAccount, error) {
	failed := domain.AgentAccountHealthFailed
	account, err := s.accounts.Update(ctx, id, domain.UpdateAgentAccountParams{Health: &failed})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("fail account health: %w", err))
	}
	return account, nil
}

// UpdateAgentAccount mutates account metadata. A field is only updated when the
// request set the corresponding optional pointer (present-only semantics).
func (s *Server) UpdateAgentAccount(ctx context.Context, req *connect.Request[pb.UpdateAgentAccountRequest]) (*connect.Response[pb.UpdateAgentAccountResponse], error) {
	msg := req.Msg
	if strings.TrimSpace(msg.Id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	params := domain.UpdateAgentAccountParams{}
	if msg.Label != nil {
		v := strings.TrimSpace(*msg.Label)
		if v == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("label cannot be empty"))
		}
		if isReservedAccountLabel(v) {
			return nil, connect.NewError(connect.CodeInvalidArgument,
				fmt.Errorf("label %q is reserved for the system-default account", account.UnmanagedLocalCredentialsLabel))
		}
		params.Label = &v
	}
	if msg.Priority != nil {
		v := int(*msg.Priority)
		params.Priority = &v
	}
	if msg.Status != nil {
		v := strings.TrimSpace(*msg.Status)
		if !validAccountStatus(v) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown status: %s", v))
		}
		st := domain.AgentAccountStatus(v)
		params.Status = &st
	}
	// allowed_models is a proto3 repeated field with no presence: a non-empty
	// list replaces the set. Clearing to empty is not expressible on this path.
	if len(msg.AllowedModels) > 0 {
		allowed := append([]string(nil), msg.AllowedModels...)
		params.AllowedModels = &allowed
	}

	var previousLabel string
	if params.Label != nil {
		if before, getErr := s.accounts.Get(ctx, msg.Id); getErr == nil {
			previousLabel = before.Label
		}
	}
	account, err := s.accounts.Update(ctx, msg.Id, params)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("update account: %w", err))
	}
	if params.Label != nil {
		s.relabelAccountIdentity(ctx, account, previousLabel)
	}
	s.publishAgentAccountsChanged()
	return connect.NewResponse(&pb.UpdateAgentAccountResponse{Account: accountToProto(account, s.credentialDevices.Readiness())}), nil
}

// RemoveAgentAccount purges every trace of an account, most-sensitive artifact first:
// the on-disk credential materialization, then the keyring credential, then the
// metadata row. A missing credential (domain.ErrCredentialNotFound) is
// tolerated — D9 accounts may never have stored a blob.
func (s *Server) RemoveAgentAccount(ctx context.Context, req *connect.Request[pb.RemoveAgentAccountRequest]) (*connect.Response[pb.RemoveAgentAccountResponse], error) {
	id := strings.TrimSpace(req.Msg.Id)
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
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
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("purge account materialization: %w", err))
		}
	}
	// Then the credential, still BEFORE the metadata row. If the row were deleted
	// first and the keyring delete then failed, the secret would be stranded (the
	// CLI resolves the now-absent account to CodeNotFound on retry).
	// Credential-before-row keeps the "no orphaned secret" invariant and leaves
	// removal retryable on a transient keyring error — a missing credential (D9
	// accounts) is tolerated.
	if err := s.accountCreds.Delete(id); err != nil && !errors.Is(err, domain.ErrCredentialNotFound) {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("delete account credential: %w", err))
	}
	if err := s.accounts.Delete(ctx, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("delete account: %w", err))
	}
	s.publishAgentAccountsChanged()
	return connect.NewResponse(&pb.RemoveAgentAccountResponse{}), nil
}

// TestAgentAccount validates the account's stored credential and, when a provider
// verification runner is wired, runs a trivial provider invocation. It records
// the outcome (last_test_ok_at / last_test_error) and never mutates a running
// session. A malformed or missing credential records last_test_error and
// returns an OK result — it does NOT error the RPC. A locked/unreadable keyring
// is surfaced as CodeInternal.
func (s *Server) TestAgentAccount(ctx context.Context, req *connect.Request[pb.TestAgentAccountRequest]) (*connect.Response[pb.TestAgentAccountResponse], error) {
	id := strings.TrimSpace(req.Msg.Id)
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	account, err := s.accounts.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
	}
	if s.accountCreds == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("account credential store not configured"))
	}

	provider := string(account.Provider)

	blob, err := s.accountCreds.Load(id)
	if err != nil {
		if errors.Is(err, domain.ErrCredentialNotFound) {
			// Absent credential is a test failure, not an RPC error.
			return s.recordAndRespond(ctx, id, false, "no credential stored for account")
		}
		// A locked/unreadable keyring is an infrastructure failure.
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load account credential: %w", err))
	}

	if err := validateCredentialBlob(provider, blob); err != nil {
		return s.recordAndRespond(ctx, id, false, err.Error())
	}
	if profile, _ := parseUpstreamCredential(provider, blob); profile != nil {
		return s.testUpstreamAccount(ctx, id, profile)
	}

	// Credential is well-formed. Run provider verification when a runner is
	// wired; otherwise degrade cleanly and report that verification is
	// unavailable.
	if s.accountSmoke == nil {
		return s.recordAndRespond(ctx, id, false, liveSmokeUnavailableDetail)
	}
	if err := s.accountSmoke.Smoke(ctx, id, provider, blob); err != nil {
		if errors.Is(err, accountwiring.ErrAuthCheckNotRecorded) {
			// The verification ran, but its durable result could not be
			// committed, so the row's eligibility state still describes an
			// older run. Reporting the live outcome here would let a caller
			// read "credential works" while the resolver keeps refusing the
			// account on a stale auth_invalid verdict.
			//
			// This is an infrastructure failure, treated like a locked keyring
			// above, and deliberately NOT routed through recordAndRespond: a
			// transient store failure must not be written into last_test_error,
			// which would flip a working account to health=failed.
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if errors.Is(err, accountwiring.ErrVerificationInconclusive) {
			// Verification ran but raced a credential replacement, so its
			// result says nothing about what is stored now. Degrade like an
			// unavailable runner rather than recording a credential failure:
			// the credential may be perfectly good, and writing this into
			// last_test_error would bench it via failAccountHealth.
			return s.recordAndRespond(ctx, id, false, liveSmokeInconclusiveDetail)
		}
		if errors.Is(err, agent.ErrAgentRunnerNotLoaded) {
			// Verification couldn't run (no agent plugin loaded to execute the
			// smoke check) — not a credential failure. Degrade to the same
			// "unavailable" outcome as a missing smoke runner (see the
			// s.accountSmoke == nil branch above) so the account isn't flagged
			// failed and the registration UX stays calm.
			return s.recordAndRespond(ctx, id, false, liveSmokeUnavailableDetail)
		}
		return s.recordAndRespond(ctx, id, true, err.Error())
	}
	return s.recordAndRespond(ctx, id, true, "")
}

// recordAndRespond persists a TestAgentAccount outcome and builds the response.
// detail == "" with liveSmokeRan means verification passed (records
// last_test_ok_at); a non-empty detail records last_test_error and clears
// last_test_ok_at. The account metadata is re-read so the response reflects the
// recorded result.
//
// A passing live verification also restores health=ok. RecordTestResult empties
// last_test_error, so without the restore a previously failed row is left
// health=failed with NO reason: rotation and binding keep skipping it, and the
// prefix that let MarkInjectionFailureCleared heal a self-clearing failure is gone, so
// nothing short of a credential refresh ever brings it back. A provider that
// just accepted a real invocation on this credential is the strongest evidence
// of health this daemon has — the same verdict RefreshAgentAccount's test_after_save
// already restores on.
func (s *Server) recordAndRespond(ctx context.Context, id string, liveSmokeRan bool, detail string) (*connect.Response[pb.TestAgentAccountResponse], error) {
	var okAt *time.Time
	if detail == "" {
		now := time.Now().UTC()
		okAt = &now
	}
	if err := s.accounts.RecordTestResult(ctx, id, okAt, detail); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("record account test result: %w", err))
	}
	var account *domain.AgentAccount
	if liveSmokeRan && detail == "" {
		restored, err := s.restoreAccountHealth(ctx, id)
		if err != nil {
			return nil, err
		}
		account = restored
	} else {
		got, err := s.accounts.Get(ctx, id)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("account not found: %s", id))
			}
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
		}
		account = got
		// The mirror of the restore above. A live run whose verdict is
		// auth_invalid means the provider refused this credential, so the row
		// reads failed everywhere instead of "ok" with a veto mark beside it.
		// Only a passing test or a reauth restores it.
		if liveSmokeRan && got.IsAuthInvalid() && got.Health != domain.AgentAccountHealthFailed {
			failed, err := s.failAccountHealth(ctx, id)
			if err != nil {
				return nil, err
			}
			account = failed
		}
	}
	respDetail := detail
	if respDetail == "" {
		respDetail = "credential test passed"
	}
	s.publishAgentAccountsChanged()
	return connect.NewResponse(&pb.TestAgentAccountResponse{
		Account:      accountToProto(account, s.credentialDevices.Readiness()),
		LiveSmokeRan: liveSmokeRan,
		Detail:       respDetail,
	}), nil
}

// validateCredentialBlob checks a stored credential is well-formed for its
// provider before provider verification spends an invocation on it.
// claude: a non-empty setup-token string. codex: JSON carrying
// access/refresh/id_token keys.
func validateCredentialBlob(provider string, blob []byte) error {
	switch domain.AgentAccountProvider(provider) {
	case domain.AgentAccountProviderClaude:
		if len(bytes.TrimSpace(blob)) == 0 {
			return fmt.Errorf("claude credential is empty")
		}
		if agentcred.IsUpstreamProfileBlob(blob) {
			if _, err := agentcred.ParseUpstreamProfile(blob); err != nil {
				return err
			}
		}
		return nil
	case domain.AgentAccountProviderCodex:
		blob = normalizeCredentialBlobForSave(provider, blob)
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(blob, &payload); err != nil {
			return fmt.Errorf("codex credential is not valid JSON")
		}
		for _, k := range []string{"access", "refresh", "id_token"} {
			if _, ok := payload[k]; !ok {
				return fmt.Errorf("codex credential missing %q field", k)
			}
		}
		return nil
	case domain.AgentAccountProviderAntigravity:
		var payload struct {
			Token struct {
				AccessToken  string `json:"access_token"`
				RefreshToken string `json:"refresh_token"`
			} `json:"token"`
		}
		if err := json.Unmarshal(blob, &payload); err != nil {
			return fmt.Errorf("antigravity credential is not valid JSON")
		}
		if strings.TrimSpace(payload.Token.RefreshToken) == "" && strings.TrimSpace(payload.Token.AccessToken) == "" {
			return fmt.Errorf("antigravity credential missing token.refresh_token or token.access_token")
		}
		return nil
	default:
		return fmt.Errorf("unknown provider: %s", provider)
	}
}

func normalizeCredentialBlobForSave(provider string, blob []byte) []byte {
	if domain.AgentAccountProvider(provider) != domain.AgentAccountProviderCodex {
		return blob
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(blob, &payload); err != nil || payload == nil {
		return blob
	}
	var tokens map[string]json.RawMessage
	if err := json.Unmarshal(payload["tokens"], &tokens); err != nil || tokens == nil {
		return blob
	}
	for _, field := range []struct {
		token string
		top   string
	}{
		{token: "access_token", top: "access"},
		{token: "refresh_token", top: "refresh"},
		{token: "id_token", top: "id_token"},
	} {
		raw, ok := tokens[field.token]
		if !ok || len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		payload[field.top] = append(json.RawMessage(nil), raw...)
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return blob
	}
	return out
}

func sameCredential(provider string, left, right []byte) bool {
	switch domain.AgentAccountProvider(provider) {
	case domain.AgentAccountProviderClaude:
		return bytes.Equal(bytes.TrimSpace(left), bytes.TrimSpace(right))
	case domain.AgentAccountProviderAntigravity:
		leftTokens, leftOK := antigravityCredentialTokens(left)
		rightTokens, rightOK := antigravityCredentialTokens(right)
		return leftOK && rightOK && leftTokens == rightTokens
	default:
		leftTokens, leftOK := codexCredentialTokens(left)
		rightTokens, rightOK := codexCredentialTokens(right)
		return leftOK && rightOK && leftTokens == rightTokens
	}
}

type antigravityCredentialKey struct {
	access  string
	refresh string
	email   string
}

func antigravityCredentialTokens(blob []byte) (antigravityCredentialKey, bool) {
	var payload struct {
		Token struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"token"`
		IDTokenEmail string `json:"id_token_email"`
	}
	if err := json.Unmarshal(blob, &payload); err != nil {
		return antigravityCredentialKey{}, false
	}
	key := antigravityCredentialKey{
		access:  strings.TrimSpace(payload.Token.AccessToken),
		refresh: strings.TrimSpace(payload.Token.RefreshToken),
		email:   strings.ToLower(strings.TrimSpace(payload.IDTokenEmail)),
	}
	if key.refresh == "" && key.access == "" {
		return antigravityCredentialKey{}, false
	}
	return key, true
}

type codexCredentialKey struct {
	access  string
	refresh string
	idToken string
}

func codexCredentialTokens(blob []byte) (codexCredentialKey, bool) {
	var payload struct {
		Access  string `json:"access"`
		Refresh string `json:"refresh"`
		IDToken string `json:"id_token"`
		Tokens  *struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			IDToken      string `json:"id_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(blob, &payload); err != nil {
		return codexCredentialKey{}, false
	}
	key := codexCredentialKey{
		access:  payload.Access,
		refresh: payload.Refresh,
		idToken: payload.IDToken,
	}
	if payload.Tokens != nil {
		if payload.Tokens.AccessToken != "" {
			key.access = payload.Tokens.AccessToken
		}
		if payload.Tokens.RefreshToken != "" {
			key.refresh = payload.Tokens.RefreshToken
		}
		if payload.Tokens.IDToken != "" {
			key.idToken = payload.Tokens.IDToken
		}
	}
	if key.access == "" || key.refresh == "" || key.idToken == "" {
		return codexCredentialKey{}, false
	}
	return key, true
}

// isReservedAccountLabel reports whether label collides (case-insensitively)
// with the reserved system-default "account 0" label. Reserving it at
// create/update time guarantees no real rotation account can ever take the
// "Unmanaged local credentials" label, which keeps the apiversion V20260706
// down-convert (keyed on that literal for the switch response, which carries no
// account id) unambiguous — a pinned client only ever sees "System default"
// restored for the genuine unbound target.
func isReservedAccountLabel(label string) bool {
	return strings.EqualFold(strings.TrimSpace(label), account.UnmanagedLocalCredentialsLabel)
}

func validAccountProvider(p string) bool {
	switch domain.AgentAccountProvider(p) {
	case domain.AgentAccountProviderClaude, domain.AgentAccountProviderCodex, domain.AgentAccountProviderAntigravity:
		return true
	default:
		return false
	}
}

func validAccountStatus(s string) bool {
	switch domain.AgentAccountStatus(s) {
	case domain.AgentAccountStatusActive, domain.AgentAccountStatusDisabled:
		return true
	default:
		return false
	}
}

// deriveAccountIdentity may make a network call of up to a few seconds for
// Claude, so callers run it before taking addAccountMu or a credential lock.
// Every failure yields the none identity.
func (s *Server) deriveAccountIdentity(ctx context.Context, provider, label string, credential []byte) domain.AgentAccountIdentity {
	return account.DeriveIdentity(ctx, provider, label, credential, s.claudeOrganizations)
}

// relabelAccountIdentity re-derives a Claude identity after a rename. The
// normalized label is part of the Claude digest, so keeping the old digest
// would let a different seat that later takes the old label link into this
// account's row. Any failure records none: the account stops identity linking
// rather than linking under a label it no longer has. No lock is held here, so
// the organization lookup cannot stall another account RPC.
func (s *Server) relabelAccountIdentity(ctx context.Context, a *domain.AgentAccount, previousLabel string) {
	if a.Provider != domain.AgentAccountProviderClaude || account.LabelsMatch(previousLabel, a.Label) {
		return
	}
	// The label has already committed, so a caller that goes away mid-lookup
	// must not leave the old-label digest behind.
	ctx = context.WithoutCancel(ctx)
	var credential []byte
	if s.accountCreds != nil {
		if blob, err := s.accountCreds.Load(a.ID); err == nil {
			credential = blob
		}
	}
	s.recordAccountIdentity(ctx, a, s.deriveAccountIdentity(ctx, string(a.Provider), a.Label, credential))
}

// recordAccountIdentity follows a successful credential save. Failure remains
// best-effort: the credential is already durable, so the RPC must succeed.
func (s *Server) recordAccountIdentity(ctx context.Context, a *domain.AgentAccount, identity domain.AgentAccountIdentity) {
	writer, ok := s.accounts.(accountIdentityWriter)
	if !ok {
		s.logger.Warn().Str("account_id", a.ID).Msg("account identity recording unavailable")
		return
	}
	if err := writer.SetIdentity(ctx, a.ID, identity); err != nil {
		s.logger.Warn().Err(err).Str("account_id", a.ID).Msg("could not record account identity")
		return
	}
	a.Identity = identity
}
