package server

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

// poolFamilyModels is every model id a pool's model map can answer with.
func poolFamilyModels(m agentcred.ModelMap) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range []string{m.Default, m.Opus, m.Sonnet, m.Haiku} {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// poolModelsOf reads the model map of a pool from its first readable member.
func (s *Server) poolModelsOf(members map[string][]*domain.AgentAccount, pool string) (agentcred.ModelMap, error) {
	profile, err := s.firstPoolPeerProfile(members[pool])
	if err != nil {
		return agentcred.ModelMap{}, err
	}
	if profile == nil {
		return agentcred.ModelMap{}, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("pool %s has no readable key, so its model ids are unknown", pool))
	}
	return profile.Models, nil
}

func sortedPoolNames(members map[string][]*domain.AgentAccount) []string {
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// resolveMainPoolAccount picks the account a new Claude session or chat binds
// to when the operator names a pool for the main agent. The pick is the pool's
// best eligible key; "anthropic" names the Anthropic accounts. Other agents have
// no pools. An empty pool is not a pool choice.
func (s *Server) resolveMainPoolAccount(ctx context.Context, pool, agentName, model string) (string, error) {
	if pool == "" {
		return "", nil
	}
	if agentName != string(domain.AgentAccountProviderClaude) {
		return "", connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("pool %q: pools are only for Claude sessions; this one runs %s (use --subagent-pool to choose where its Claude children run)", pool, agentName))
	}
	if s.accounts == nil || s.resolver == nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("no account registry is configured, so a pool cannot be chosen"))
	}
	if pool != models.AnthropicPool {
		members, err := s.upstreamPoolMembers(ctx)
		if err != nil {
			return "", err
		}
		if _, ok := members[pool]; !ok {
			return "", connect.NewError(connect.CodeInvalidArgument, unknownSubagentPoolError(pool, members))
		}
	}
	return s.pickPoolAccount(ctx, pool, agentName, model)
}

// pickPoolAccount returns the best eligible account of pool, or a refusal that
// names the pool when it has none.
func (s *Server) pickPoolAccount(ctx context.Context, pool, agentName, model string) (string, error) {
	id, err := s.resolver.PickInPool(ctx, agentName, pool, model, "", time.Now())
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, fmt.Errorf("pick an account in pool %s: %w", pool, err))
	}
	if id == "" || id == account.SystemDefaultAgentAccountID {
		return "", connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("pool %s has no usable account; add a key or wait for a cooling one", pool))
	}
	if err := s.policyAccountEligibility(ctx, id); err != nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("pool %s has no eligible account: %w", pool, err))
	}
	return id, nil
}

func unknownSubagentPoolError(pool string, members map[string][]*domain.AgentAccount) error {
	return fmt.Errorf("no pool named %q; existing pools: %s", pool, strings.Join(append(sortedPoolNames(members), models.AnthropicPool), ", "))
}

// resolveSubagentBinding validates the subagent pool an operator asked for
// against the main agent's account and binds it to the pool's best account. The
// zero binding means "no subagent pool". mainAccountID is the account the main
// agent runs on ("" is Anthropic). model is the model the main agent was asked
// to run, as the request gave it; it is checked with the pool's model ids.
func (s *Server) resolveSubagentBinding(ctx context.Context, agentName, mainAccountID, pool, model string) (models.SubagentBinding, error) {
	if pool == "" {
		return models.SubagentBinding{}, nil
	}
	if agentName != string(domain.AgentAccountProviderClaude) {
		return models.SubagentBinding{}, connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("a subagent pool here is only for Claude sessions and chats; this one runs %s, which has no subagent model setting. A Codex, Antigravity or Grok session's Claude children follow the subagent pool set when the session was created", agentName))
	}
	if s.accounts == nil || s.resolver == nil {
		return models.SubagentBinding{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("no account registry is configured, so a subagent pool cannot be chosen"))
	}
	req, err := s.subagentRequest(ctx, agentName, mainAccountID, model, pool)
	if err != nil {
		return models.SubagentBinding{}, err
	}
	if err := account.ValidateSubagentPool(req); err != nil {
		return models.SubagentBinding{}, connect.NewError(connect.CodeInvalidArgument, err)
	}
	accountID, err := s.pickPoolAccount(ctx, pool, agentName, model)
	if err != nil {
		return models.SubagentBinding{}, err
	}
	return models.SubagentBinding{Pool: pool, AccountID: accountID, Model: req.PoolModel}, nil
}

// subagentRequest describes a subagent-pool choice for account.ValidateSubagentPool:
// the pool the main agent's account is in, the model ids that pool can answer
// with, and the id the subagent pool stamps. mainAccountID is the account the
// main agent runs on ("" is Anthropic). mainModel is the model the request asked
// the main agent to run; "" when it asked for none. A model the operator
// changes inside the pane at runtime (/model) is not known here.
func (s *Server) subagentRequest(ctx context.Context, agentName, mainAccountID, mainModel, pool string) (account.SubagentRequest, error) {
	members, err := s.upstreamPoolMembers(ctx)
	if err != nil {
		return account.SubagentRequest{}, err
	}
	req := account.SubagentRequest{Agent: agentName, Pool: pool, MainModel: strings.TrimSpace(mainModel), KnownPools: sortedPoolNames(members)}
	if mainAccountID != "" {
		if main, getErr := s.accounts.Get(ctx, mainAccountID); getErr == nil && main != nil {
			req.MainPool = main.UpstreamName
		}
	}
	if req.MainPool != "" {
		mainModels, mErr := s.poolModelsOf(members, req.MainPool)
		if mErr != nil {
			return account.SubagentRequest{}, mErr
		}
		req.MainModels = poolFamilyModels(mainModels)
	}
	switch {
	case pool == models.AnthropicPool:
		req.PoolModel = account.AnthropicSubagentModel
	case len(members[pool]) > 0:
		poolModels, pErr := s.poolModelsOf(members, pool)
		if pErr != nil {
			return account.SubagentRequest{}, pErr
		}
		req.PoolModel = poolModels.Default
	}
	return req, nil
}

// subagentBindingRefusal checks one binding that is already in force, with the
// id it stamps recorded on it, against the main account and model it would run
// beside. The binding was validated against some earlier main pool, and the id
// it stamps is fixed, so a main pool or model that also carries that id would
// have its main requests routed to the subagent pool. refusal is the operator's
// text; err is a failure to look anything up. A binding with no recorded model
// is not checkable here: its launch is refused on its own.
func (s *Server) subagentBindingRefusal(ctx context.Context, agentName, mainAccountID, mainModel string, b models.SubagentBinding) (refusal, err error) {
	if !b.IsSet() || b.Model == "" {
		return nil, nil
	}
	req, err := s.subagentRequest(ctx, agentName, mainAccountID, mainModel, b.Pool)
	if err != nil {
		return nil, err
	}
	// The id the pane stamps is the one recorded on the binding, and a pool that
	// has since lost its accounts is not this check's business.
	req.PoolModel = b.Model
	req.KnownPools = append(req.KnownPools, b.Pool)
	return account.ValidateSubagentPool(req), nil
}

// effectiveMainModel is the model a chat's main agent runs: the one the request
// gave, else the one its session carries when both run the same agent.
func effectiveMainModel(requested string, sess *models.Session, agentName string) string {
	if m := strings.TrimSpace(requested); m != "" {
		return m
	}
	if sess != nil && sess.AgentName == agentName {
		return strings.TrimSpace(sess.Model)
	}
	return ""
}

// refuseInheritedSubagentCollision checks the subagent binding a new chat
// inherits from its session against the main pool and model the chat chose for
// itself. A session with no binding, or one the chat does not run (another
// agent), inherits nothing. mainModel is the chat's own explicit model.
func (s *Server) refuseInheritedSubagentCollision(ctx context.Context, sessionID, agentName, mainAccountID, mainModel string) error {
	if s.sessions == nil || s.accounts == nil || sessionID == "" {
		return nil
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil || sess == nil || sess.AgentName != agentName {
		return nil
	}
	inherited := sess.SubagentBinding()
	refusal, err := s.subagentBindingRefusal(ctx, agentName, mainAccountID, effectiveMainModel(mainModel, sess, agentName), inherited)
	if err != nil {
		return err
	}
	if refusal != nil {
		return connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("this chat would inherit the session's subagent pool %s, but %w; set subagent_pool for the chat (\"\" runs its subagents on its own pool)", inherited.Pool, refusal))
	}
	return nil
}

// subagentWayOut names how to clear a subagent binding that collides with a main
// pool, shown with every such refusal.
const subagentWayOut = "run `boss account switch <session> --subagent-pool same` (or `anthropic`) first"

// refuseSubagentCollisionOnMainSwitch is the check every change of a chat's main
// account passes before anything changes. A binding is validated against the
// main pool it was chosen beside; moving the main account to a pool that serves
// the id the binding stamps would send main requests down the subagent route,
// where they are signed, rotated and audited as subagent traffic. It checks the
// binding the switched chat runs, whether its own or its session's, and, since a
// same-agent switch moves the session's account too, the session's binding and
// those of the session's chats that follow its account. Rotation never reaches
// here: it picks inside the bound pool, so it cannot create a collision.
func (s *Server) refuseSubagentCollisionOnMainSwitch(ctx context.Context, sessionID, agentSessionID, targetAccountID string) error {
	if s.sessions == nil || s.agentChats == nil || s.accounts == nil {
		return nil
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil || sess == nil {
		return nil // the switch reports the missing row itself
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil || chat == nil {
		return nil
	}
	agentName := accountAgentName(chat.AgentName)
	type subject struct {
		what    string
		binding models.SubagentBinding
		model   string
	}
	subjects := []subject{{"this chat", session.EffectiveSubagentBinding(sess, chat), effectiveMainModel(chat.Model, sess, agentName)}}
	if sameAgentSessionChat(sess, chat) {
		subjects = append(subjects, subject{"the session", session.EffectiveSubagentBinding(sess, nil), strings.TrimSpace(sess.Model)})
		siblings, listErr := s.agentChats.ListBySession(ctx, sess.ID)
		if listErr != nil {
			return connect.NewError(connect.CodeInternal, fmt.Errorf("list chats of session %s: %w", sess.ID, listErr))
		}
		for _, c := range siblings {
			if c == nil || c.AgentSessionID == chat.AgentSessionID || c.AccountID != nil || c.IsRetired() || !sameAgentSessionChat(sess, c) {
				continue
			}
			subjects = append(subjects, subject{"another chat of this session", session.EffectiveSubagentBinding(sess, c), effectiveMainModel(c.Model, sess, agentName)})
		}
	}
	checked := map[string]bool{}
	for _, sub := range subjects {
		key := sub.binding.Pool + "\x00" + sub.binding.Model + "\x00" + sub.model
		if checked[key] || !sub.binding.IsSet() {
			continue
		}
		checked[key] = true
		refusal, err := s.subagentBindingRefusal(ctx, agentName, targetAccountID, sub.model, sub.binding)
		if err != nil {
			return err
		}
		if refusal != nil {
			return connect.NewError(connect.CodeInvalidArgument,
				fmt.Errorf("%s runs its subagents on pool %s, but switching the main account would make this a collision: %w; %s", sub.what, sub.binding.Pool, refusal, subagentWayOut))
		}
	}
	return nil
}

// bindNewChatPools applies a new chat's pool and subagent_pool choices to its
// create params, before any row is written so a refusal leaves nothing behind.
// pool binds the chat's own main-agent account; subagent_pool its own subagent
// pool ("" is an explicit "same pool as the main agent", unset inherits the
// session's).
func (s *Server) bindNewChatPools(ctx context.Context, msg *pb.RecordChatRequest, agentName, model string, params *domain.CreateAgentChatParams) error {
	pool := msg.GetPool()
	var sess *models.Session
	if s.sessions != nil {
		if got, err := s.sessions.Get(ctx, msg.SessionId); err == nil && got != nil {
			sess = got
		}
	}
	inheritsAccount := sess != nil && sess.AgentName == agentName && sess.AccountID != nil
	if pool == "" && msg.SubagentPool == nil {
		if model == "" {
			return nil
		}
		// A chat that names only a model still runs it beside the binding it
		// inherits.
		mainAccountID := ""
		if inheritsAccount {
			mainAccountID = *sess.AccountID
		}
		return s.refuseInheritedSubagentCollision(ctx, msg.SessionId, agentName, mainAccountID, model)
	}
	mainAccountID := ""
	var ownAccount *string
	if pool != "" {
		id, err := s.resolveMainPoolAccount(ctx, pool, agentName, model)
		if err != nil {
			return err
		}
		ownAccount, mainAccountID = &id, id
	} else if inheritsAccount {
		mainAccountID = *sess.AccountID
	}
	var binding *models.SubagentBinding
	switch {
	case msg.SubagentPool != nil:
		b, err := s.resolveSubagentBinding(ctx, agentName, mainAccountID, msg.GetSubagentPool(), effectiveMainModel(model, sess, agentName))
		if err != nil {
			return err
		}
		binding = &b
	case pool != "":
		if err := s.refuseInheritedSubagentCollision(ctx, msg.SessionId, agentName, mainAccountID, model); err != nil {
			return err
		}
	}
	// Params change only once every choice has passed, so a refusal leaves them as given.
	if ownAccount != nil {
		params.AccountID = ownAccount
	}
	if binding != nil {
		params.Subagent = binding
	}
	return nil
}

// switchChatSubagentPool changes a chat's subagent pool: it validates the
// choice, stops the chat, records the pool on the chat row and brings the chat
// back up, because a pane's settings are fixed when it starts. The pool is
// recorded only after the mid-turn and target checks pass, so a refused restart
// leaves both the row and the running pane on the old pool. The chat's main
// account is untouched.
func (s *Server) switchChatSubagentPool(ctx context.Context, msg *pb.SwitchSessionAgentAccountRequest, agentSessionID, agentName string) (*connect.Response[pb.SwitchSessionAgentAccountResponse], error) {
	if msg.AccountId != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument,
			errors.New("a subagent pool change leaves the chat's main account alone; omit account_id, or switch the account in a separate call"))
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil || chat == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat %s not found", agentSessionID))
	}
	sess, err := s.sessions.Get(ctx, msg.SessionId)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("get session %s: %w", msg.SessionId, err))
	}
	mainAccountID := ""
	switch {
	case chat.AccountID != nil:
		mainAccountID = *chat.AccountID
	case sess.AgentName == agentName && sess.AccountID != nil:
		mainAccountID = *sess.AccountID
	}
	binding, err := s.resolveSubagentBinding(ctx, agentName, mainAccountID, msg.GetSubagentPool(), effectiveMainModel(chat.Model, sess, agentName))
	if err != nil {
		return nil, err
	}
	res, err := s.executeSwitch(ctx, session.SwitchAgentAccountParams{
		SessionID:          msg.SessionId,
		AgentSessionID:     agentSessionID,
		TargetAccountID:    mainAccountID,
		Force:              msg.Force,
		RespawnSameAccount: true,
		BeforeRestart: func(ctx context.Context) error {
			return s.agentChats.SetSubagentBinding(ctx, agentSessionID, &binding)
		},
	})
	if err != nil {
		return nil, err
	}
	notice := "subagents run on the main pool; the chat restarted to apply it"
	if binding.IsSet() {
		notice = "subagents run on pool " + binding.Pool + "; the chat restarted to apply it"
	}
	return connect.NewResponse(&pb.SwitchSessionAgentAccountResponse{
		Resumed: res.Resumed, TargetLabel: res.TargetLabel, NoticeText: notice,
	}), nil
}
