package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// agentOptionCache holds what every agent's accounts have left.
type agentOptionCache struct {
	mu      sync.Mutex
	until   time.Time
	budgets map[string]agentBudget
}

// agentBudget is what the accounts of one agent have left together.
type agentBudget struct {
	// free and used count the accounts that can and cannot run now.
	free, used int
	// weeklyLeft is the most any free account has left, nil when none says.
	weeklyLeft *float64
	// freeAt is when the first used account can run again.
	freeAt time.Time
}

// withAgentOptions says which agents can take the chat over, and that its own is
// at its limit.
func (s *Server) withAgentOptions(ctx context.Context, resp *pb.GetChatTranscriptResponse, chat *domain.AgentChat) {
	if s.chatHandovers == nil || chat == nil {
		return
	}
	resp.AgentOptions, resp.AgentLimit = s.agentsFor(ctx, chat)
	if resp.AgentLimit != nil {
		resp.AgentLimit.IsWaiting = s.isWaitingForLimit(ctx, chat.AgentSessionID)
	}
}

func (s *Server) agentsFor(ctx context.Context, chat *domain.AgentChat) ([]*pb.ChatAgentOption, *pb.ChatAgentLimit) {
	budgets := s.agentBudgets(ctx)
	own := accountAgentName(chat.AgentName)
	var options []*pb.ChatAgentOption
	for _, name := range s.agentClients.Names() {
		budget := budgets[name]
		if name != own && (budget.free > 0 || budget.used == 0) {
			options = append(options, &pb.ChatAgentOption{AgentName: name, WeeklyLeft: budget.weeklyLeft})
		}
	}
	// The one with the most left first; one nobody can say anything about last.
	slices.SortStableFunc(options, func(a, b *pb.ChatAgentOption) int {
		left := func(o *pb.ChatAgentOption) float64 {
			if o.WeeklyLeft == nil {
				return -1
			}
			return o.GetWeeklyLeft()
		}
		switch la, lb := left(a), left(b); {
		case la > lb:
			return -1
		case la < lb:
			return 1
		}
		return strings.Compare(a.GetAgentName(), b.GetAgentName())
	})
	return options, s.agentLimit(chat, budgets[own])
}

// agentLimit is nil while another account of the same agent can go on, which
// Bossanova moves the chat to by itself.
func (s *Server) agentLimit(chat *domain.AgentChat, own agentBudget) *pb.ChatAgentLimit {
	if s.chatStatus == nil || own.free > 0 {
		return nil
	}
	entry := s.chatStatus.Get(chat.AgentSessionID)
	if entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		return nil
	}
	limit := &pb.ChatAgentLimit{UsedUpAccountCount: int32(own.used)}
	at := entry.ResetAt
	if !own.freeAt.IsZero() {
		at = own.freeAt
	}
	if at.After(time.Now()) {
		limit.ResetsAt = timestamppb.New(at)
	}
	return limit
}

func (s *Server) agentBudgets(ctx context.Context) map[string]agentBudget {
	cache := &s.agentOptions
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := time.Now()
	if now.Before(cache.until) || s.accounts == nil {
		return cache.budgets
	}
	accounts, err := s.accounts.List(ctx)
	if err != nil {
		s.logger.Warn().Err(err).Msg("read what the agents have left failed")
		return cache.budgets
	}
	budgets := map[string]agentBudget{}
	for _, account := range accounts {
		// A key of another company's service is chosen on purpose only.
		if account.Status != domain.AgentAccountStatusActive || account.UpstreamName != "" {
			continue
		}
		name := string(account.Provider)
		budgets[name] = budgets[name].with(account, now)
	}
	cache.budgets, cache.until = budgets, now.Add(agentOptionsFor)
	return budgets
}

func (b agentBudget) with(account *domain.AgentAccount, now time.Time) agentBudget {
	if account.Health != domain.AgentAccountHealthOK || account.IsAuthInvalid() {
		b.used++
		return b
	}
	usage := account.Usage
	freeAt := account.CooldownUntil
	if usage != nil && usage.Util7d >= 1 {
		freeAt = usage.Reset7d
	}
	if freeAt != nil && freeAt.After(now) {
		b.used++
		if b.freeAt.IsZero() || freeAt.Before(b.freeAt) {
			b.freeAt = *freeAt
		}
		return b
	}
	b.free++
	if usage != nil && usage.FetchedAt != nil {
		if left := max(0, 1-usage.Util7d); b.weeklyLeft == nil || left > *b.weeklyLeft {
			b.weeklyLeft = &left
		}
	}
	return b
}
