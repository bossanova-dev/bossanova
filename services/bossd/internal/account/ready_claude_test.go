package account

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// Proves onboarding-auth.AC551804. Every real Claude launch readies Claude Code
// first, also one on Claude's own login; describing a chat, or launching another
// agent, does not.
func TestResolveSpawnEnv_ReadiesClaude(t *testing.T) {
	var asked []bool
	r := NewResolver(nil, nil, zerolog.Nop(), WithReadyClaude(func(_ context.Context, managed bool) error {
		asked = append(asked, managed)
		return nil
	}))
	_, _ = r.ResolveSpawnEnv(context.Background(), SystemDefaultAgentAccountID, "claude", time.Now())
	_, _ = r.ResolveSpawnEnv(context.Background(), SystemDefaultAgentAccountID, "codex", time.Now())
	_, _ = r.ResolveSpawnEnvForProbe(context.Background(), SystemDefaultAgentAccountID, "claude", time.Now())
	if len(asked) != 1 || asked[0] {
		t.Fatalf("readied %v, want one launch on Claude's own login", asked)
	}
}
