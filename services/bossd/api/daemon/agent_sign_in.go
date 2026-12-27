package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/agentsignin"
	"github.com/recurser/bossd/internal/domain"
)

var errSignInNotWired = connect.NewError(connect.CodeUnimplemented, errors.New("this daemon cannot sign in to agents"))

// StartAgentSignIn implements DaemonService.StartAgentSignIn.
func (s *Server) StartAgentSignIn(ctx context.Context, req *connect.Request[pb.StartAgentSignInRequest]) (*connect.Response[pb.StartAgentSignInResponse], error) {
	if s.signIns == nil {
		return nil, errSignInNotWired
	}
	provider, accountID := req.Msg.GetProvider(), req.Msg.GetAccountId()
	if accountID != "" {
		existing, err := s.accounts.Get(ctx, accountID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("that account isn’t on this computer any more"))
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get account: %w", err))
		}
		if existing.UpstreamName != "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this account uses a key, not a sign-in, so give it a new key instead"))
		}
		provider = string(existing.Provider)
	}
	status, err := s.signIns.Start(provider, accountID)
	if err != nil {
		return nil, signInError(err)
	}
	return connect.NewResponse(&pb.StartAgentSignInResponse{SignIn: signInToProto(status)}), nil
}

// GetAgentSignIn implements DaemonService.GetAgentSignIn.
func (s *Server) GetAgentSignIn(_ context.Context, req *connect.Request[pb.GetAgentSignInRequest]) (*connect.Response[pb.GetAgentSignInResponse], error) {
	if s.signIns == nil {
		return nil, errSignInNotWired
	}
	status, err := s.signIns.Get(req.Msg.GetId())
	if err != nil {
		return nil, signInError(err)
	}
	return connect.NewResponse(&pb.GetAgentSignInResponse{SignIn: signInToProto(status)}), nil
}

// SubmitAgentSignInCode implements DaemonService.SubmitAgentSignInCode.
func (s *Server) SubmitAgentSignInCode(_ context.Context, req *connect.Request[pb.SubmitAgentSignInCodeRequest]) (*connect.Response[pb.SubmitAgentSignInCodeResponse], error) {
	if s.signIns == nil {
		return nil, errSignInNotWired
	}
	status, err := s.signIns.Submit(req.Msg.GetId(), req.Msg.GetCode())
	if err != nil {
		return nil, signInError(err)
	}
	return connect.NewResponse(&pb.SubmitAgentSignInCodeResponse{SignIn: signInToProto(status)}), nil
}

// CancelAgentSignIn implements DaemonService.CancelAgentSignIn.
func (s *Server) CancelAgentSignIn(_ context.Context, req *connect.Request[pb.CancelAgentSignInRequest]) (*connect.Response[pb.CancelAgentSignInResponse], error) {
	if s.signIns == nil {
		return nil, errSignInNotWired
	}
	s.signIns.Cancel(req.Msg.GetId())
	return connect.NewResponse(&pb.CancelAgentSignInResponse{}), nil
}

func signInError(err error) error {
	var refusal *agentsignin.Refusal
	if errors.As(err, &refusal) {
		return connect.NewError(connect.CodeFailedPrecondition, refusal)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// storeSignIn is the agentsignin.Store. Signing in to an account that is
// already here renews it, whether or not the person said which one they meant.
func (s *Server) storeSignIn(ctx context.Context, provider, accountID string, credential []byte) (string, error) {
	accounts, err := s.accounts.ListByProvider(ctx, domain.AgentAccountProvider(provider))
	if err != nil {
		return "", fmt.Errorf("list accounts: %w", err)
	}
	label := signInLabel(provider, credential, accounts)
	if accountID == "" {
		identity := s.deriveAccountIdentity(ctx, provider, label, credential)
		if i := slices.IndexFunc(accounts, func(a *domain.AgentAccount) bool {
			return identity.IsConfident() && a.Identity == identity
		}); i >= 0 {
			accountID = accounts[i].ID
		}
	}
	name := agentDisplayName(provider)
	refused := agentsignin.Refuse(name + " accepted the sign-in, but wouldn’t run with it. Check that the account’s plan includes " + name + ", then start again.")

	if accountID != "" {
		resp, err := s.RefreshAgentAccount(ctx, connect.NewRequest(&pb.RefreshAgentAccountRequest{Id: accountID, Credential: credential, TestAfterSave: true}))
		if err != nil {
			return "", storeSignInError(err)
		}
		if resp.Msg.GetLiveSmokeRan() && resp.Msg.GetAccount().GetLastTestError() != "" {
			return "", refused
		}
		return accountID, nil
	}

	added, err := s.AddAgentAccount(ctx, connect.NewRequest(&pb.AddAgentAccountRequest{Provider: provider, Label: label, Credential: credential}))
	if err != nil {
		return "", storeSignInError(err)
	}
	id := added.Msg.GetAccount().GetId()
	tested, err := s.TestAgentAccount(ctx, connect.NewRequest(&pb.TestAgentAccountRequest{Id: id}))
	if err != nil {
		// Whether it works isn't known, and the first chat will tell.
		s.logger.Warn().Err(err).Str("account_id", id).Msg("a new sign-in could not be tried")
		return id, nil
	}
	if tested.Msg.GetLiveSmokeRan() && tested.Msg.GetAccount().GetLastTestError() != "" {
		if _, err := s.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{Id: id})); err != nil {
			s.logger.Warn().Err(err).Str("account_id", id).Msg("an account that does not work could not be removed")
		}
		return "", refused
	}
	return id, nil
}

// storeSignInError passes on that an account is already here, and leaves the
// rest, which can hold a path, to the log.
func storeSignInError(err error) error {
	var coded *connect.Error
	if errors.As(err, &coded) && coded.Code() == connect.CodeAlreadyExists {
		return agentsignin.Refuse("That account is already on this computer.")
	}
	return err
}

// signInLabel names a new account by its email address where the credential
// has one, and by its provider otherwise. No other account of accounts has it.
func signInLabel(provider string, credential []byte, accounts []*domain.AgentAccount) string {
	var claims struct {
		IDToken string `json:"id_token"`
		Email   string `json:"id_token_email"`
	}
	base := agentDisplayName(provider)
	if json.Unmarshal(credential, &claims) == nil {
		if email, ok := agentcred.EmailFromIDToken(claims.IDToken); ok {
			base = email
		} else if email := strings.TrimSpace(claims.Email); email != "" {
			base = email
		}
	}
	label := base
	for n := 2; slices.ContainsFunc(accounts, func(a *domain.AgentAccount) bool { return account.LabelsMatch(a.Label, label) }); n++ {
		label = fmt.Sprintf("%s %d", base, n)
	}
	return label
}

func agentDisplayName(provider string) string {
	if provider == "" {
		return "The agent"
	}
	return strings.ToUpper(provider[:1]) + provider[1:]
}

func signInToProto(s agentsignin.Status) *pb.AgentSignIn {
	states := map[agentsignin.State]pb.AgentSignInState{
		agentsignin.Starting: pb.AgentSignInState_AGENT_SIGN_IN_STATE_STARTING,
		agentsignin.Waiting:  pb.AgentSignInState_AGENT_SIGN_IN_STATE_WAITING,
		agentsignin.Checking: pb.AgentSignInState_AGENT_SIGN_IN_STATE_CHECKING,
		agentsignin.Done:     pb.AgentSignInState_AGENT_SIGN_IN_STATE_DONE,
		agentsignin.Failed:   pb.AgentSignInState_AGENT_SIGN_IN_STATE_FAILED,
	}
	return &pb.AgentSignIn{
		Id: s.ID, Provider: s.Provider, State: states[s.State], Link: s.Link, Code: s.Code,
		IsCodeWanted: s.IsCodeWanted, Failure: s.Failure, AccountId: s.AccountID,
	}
}
