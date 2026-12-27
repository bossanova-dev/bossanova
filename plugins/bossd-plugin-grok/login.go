package main

import (
	"context"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/statusdetect"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const grokLoginRemedy = "run `grok login`"

// CheckLogin reads the status line `grok models` prints first. Grok has no
// login status command.
func (s *Server) CheckLogin(ctx context.Context, _ *bossanovav1.CheckLoginRequest) (*bossanovav1.CheckLoginResponse, error) {
	status := classifyLoginStatus(agentruntime.RunLoginStatus(ctx, agentruntime.LoginStatusProbe{
		Shell:   s.runner.loginShell,
		Argv:    []string{"grok", "models"},
		Factory: s.runner.cmdFactory,
		Timeout: sharedplugin.AgentLoginProbeTimeout,
	}))
	resp := &bossanovav1.CheckLoginResponse{Status: status}
	if status == bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT {
		resp.Remedy = grokLoginRemedy
	}
	return resp, nil
}

func classifyLoginStatus(out agentruntime.LoginStatusOutput) bossanovav1.AgentLoginStatus {
	if out.Err != nil || out.ExitCode != 0 {
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN
	}
	text := string(statusdetect.StripANSI(out.Output))
	switch {
	case strings.Contains(text, "You are not authenticated"):
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT
	case strings.Contains(text, "You are logged in"), strings.Contains(text, "You are using XAI_API_KEY"),
		strings.Contains(text, "You are authenticated via"), strings.Contains(text, "is using its own API key"):
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN
	default:
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN
	}
}
