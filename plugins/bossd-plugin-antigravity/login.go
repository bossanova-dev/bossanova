package main

import (
	"context"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/statusdetect"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const agyLoginRemedy = "run `agy login`"

// CheckLogin asks agy whether anyone is signed in. An agy too old to have the
// command answers with something else, which reads as unknown.
func (s *Server) CheckLogin(ctx context.Context, _ *bossanovav1.CheckLoginRequest) (*bossanovav1.CheckLoginResponse, error) {
	status := classifyLoginStatus(agentruntime.RunLoginStatus(ctx, agentruntime.LoginStatusProbe{
		Shell:   s.runner.loginShell,
		Argv:    []string{"agy", "login", "--status"},
		Factory: s.runner.cmdFactory,
		Timeout: sharedplugin.AgentLoginProbeTimeout,
	}))
	resp := &bossanovav1.CheckLoginResponse{Status: status}
	if status == bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT {
		resp.Remedy = agyLoginRemedy
	}
	return resp, nil
}

func classifyLoginStatus(out agentruntime.LoginStatusOutput) bossanovav1.AgentLoginStatus {
	if out.Err != nil {
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN
	}
	text := string(statusdetect.StripANSI(out.Output))
	switch {
	case out.ExitCode == 1 && strings.Contains(text, "not signed in"):
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT
	case out.ExitCode == 0 && strings.Contains(text, "Signed in"):
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN
	default:
		return bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN
	}
}
