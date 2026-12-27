package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/detach"
)

const maxModelLen = 200

// validateModel intentionally does NOT enumerate model names: new and
// deprecated models must work with zero code change. The agent CLI is the
// source of truth and rejects unknown models at runtime. The only constraint
// here is a sanity length cap to bound stored/forwarded data.
func (s *Server) validateModel(model string) error {
	if len(strings.TrimSpace(model)) > maxModelLen {
		return fmt.Errorf("model too long (max %d chars)", maxModelLen)
	}
	return nil
}

// validateEffort refuses an effort level the agent does not list. Effort stays
// opaque otherwise: an agent that lists no efforts, or cannot list models,
// accepts any value and its CLI decides at launch.
func (s *Server) validateEffort(ctx context.Context, agentName, effort string) error {
	if effort == "" {
		return nil
	}
	if len(effort) > maxModelLen {
		return fmt.Errorf("effort too long (max %d chars)", maxModelLen)
	}
	accepted := s.agentEfforts(ctx, agentName)
	if len(accepted) == 0 || slices.Contains(accepted, effort) {
		return nil
	}
	return fmt.Errorf("agent %q does not accept effort %q; want one of %s", agentName, effort, strings.Join(accepted, ", "))
}

// agentEffortsTTL bounds how long an agent's effort list is reused. Listing
// models can start the agent's CLI (codex app-server), and a project apply
// updates every cron in turn. A failed listing is reused for
// agentEffortsFailureTTL, so one apply waits out a hung agent once rather than
// once per job.
const (
	agentEffortsTTL        = time.Minute
	agentEffortsFailureTTL = 15 * time.Second
	// agentEffortsListBudget outlasts codex's own 20s listing timeout.
	agentEffortsListBudget = 30 * time.Second
)

// agentEffortCache shares one listing per agent between concurrent callers.
// The mutex guards only the map, never a listing, so a hung agent holds up
// neither another agent's callers nor a caller that gives up.
type agentEffortCache struct {
	flights detach.Group
	mu      sync.Mutex
	byAgent map[string]cachedAgentEfforts
}

type cachedAgentEfforts struct {
	efforts   []string
	expiresAt time.Time
}

func (c *agentEffortCache) fresh(agentName string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cached, ok := c.byAgent[agentName]
	if !ok || !time.Now().Before(cached.expiresAt) {
		return nil, false
	}
	return cached.efforts, true
}

func (c *agentEffortCache) store(agentName string, efforts []string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byAgent == nil {
		c.byAgent = map[string]cachedAgentEfforts{}
	}
	c.byAgent[agentName] = cachedAgentEfforts{efforts: efforts, expiresAt: time.Now().Add(ttl)}
}

// agentEfforts is every effort level any of the agent's models lists, in the
// agent's order. It is nil, meaning "not checked", when the agent cannot list
// models, its listing failed, or ctx ends first.
func (s *Server) agentEfforts(ctx context.Context, agentName string) []string {
	lister, ok := s.agentClients.Client(agentName).(agentModelLister)
	if !ok {
		return nil
	}
	if efforts, ok := s.effortLists.fresh(agentName); ok {
		return efforts
	}
	efforts, err := detach.Flight(ctx, &s.effortLists.flights, s.logger, agentName, agentEffortsListBudget,
		func(ctx context.Context) ([]string, error) {
			efforts, err := listAgentEfforts(ctx, lister)
			if err != nil {
				s.logger.Warn().Err(err).Str("agent", agentName).Msg("validateEffort: agent models unavailable; effort not checked")
				s.effortLists.store(agentName, nil, agentEffortsFailureTTL)
				return nil, err
			}
			s.effortLists.store(agentName, efforts, agentEffortsTTL)
			return efforts, nil
		})
	if err != nil {
		return nil
	}
	return efforts
}

func listAgentEfforts(ctx context.Context, lister agentModelLister) ([]string, error) {
	resp, err := lister.ListModels(ctx, &pb.ListModelsRequest{})
	if err != nil && status.Code(err) != codes.Unimplemented {
		return nil, err
	}
	var efforts []string
	for _, model := range resp.GetModels() {
		for _, effort := range model.GetSupportedEfforts() {
			if !slices.Contains(efforts, effort) {
				efforts = append(efforts, effort)
			}
		}
	}
	return efforts, nil
}

func effectiveAgentSetting(agentName, key, requested string) string {
	if requested != "" {
		return requested
	}
	settings, err := config.Load()
	if err == nil {
		if value := config.PluginConfigString(&settings, agentName, key); value != "" {
			return value
		}
	}
	return defaultAgentSetting(agentName, key)
}

func defaultAgentSetting(agentName, key string) string {
	if key != "effort" {
		return ""
	}
	switch agentName {
	case "claude":
		return "high"
	case "codex":
		return "medium"
	default:
		return ""
	}
}
