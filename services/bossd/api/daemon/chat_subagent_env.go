package server

import (
	"context"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// resolveChatSpawnEnv is resolveChatAccountEnvForSpawn plus the chat's subagent
// pool marker. Every chat spawn and probe goes through it, so the environment a
// probe describes is the one a launch gets. A chat with no subagent pool of its
// own or its session's gets exactly the account env.
func (s *Server) resolveChatSpawnEnv(ctx context.Context, sess *models.Session, chat *domain.AgentChat, defaultAccountID string, use accountUseRecording) (map[string]string, error) {
	env, err := s.resolveChatAccountEnvForSpawn(ctx, sess, chat, defaultAccountID, use)
	if err != nil || s.lifecycle == nil {
		return env, err
	}
	return s.lifecycle.ApplySubagentEnv(sess, chat, env)
}
