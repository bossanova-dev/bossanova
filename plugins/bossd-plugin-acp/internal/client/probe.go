package client

import (
	"context"
	"errors"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// Probe is what an agent says about itself without a chat.
type Probe struct {
	Options state.Options `json:"options"`
	Login   Login         `json:"login"`
}

// Login is whether an agent is signed in.
type Login string

const (
	SignedIn  Login = "in"
	SignedOut Login = "out"
	// LoginUnknown is an agent that opens a session without saying.
	LoginUnknown Login = "unknown"
)

// silent is the host of a probe, which shows nothing and is asked nothing.
type silent struct{ Host }

func (silent) Show(state.Record) {}

// Ask starts the agent, reads what it offers and stops it. An agent that can
// only say so for an open session has one opened and closed.
func Ask(ctx context.Context, dir state.Dir, agent state.Agent, workDir string) (Probe, error) {
	s := newSession(Options{Dir: dir, Agent: agent, WorkDir: workDir, Host: silent{}}, nil)
	if err := s.launch(); err != nil {
		return Probe{}, err
	}
	defer s.end()
	if err := s.initialize(ctx); err != nil {
		return Probe{}, s.explain(err)
	}
	options, err := s.readOptions(ctx)
	if isAuthRequired(err) {
		return Probe{Login: SignedOut}, nil
	}
	if err != nil {
		return Probe{}, s.explain(err)
	}
	p := Probe{Options: offered(options), Login: s.login(ctx)}
	if len(p.Options.Models) > 0 {
		err = dir.SaveOptions(p.Options)
	}
	return p, err
}

// login asks the agent whether it is signed in. Many open a session and refuse
// only its first message, so an open session proves nothing by itself.
func (s *Session) login(ctx context.Context) Login {
	if len(s.methods) == 0 {
		return SignedIn
	}
	if s.capabilities.Auth.Status == nil {
		return LoginUnknown
	}
	resp, err := s.conn.UnstableAuthStatus(ctx, acp.UnstableAuthStatusRequest{})
	switch {
	case err != nil:
	case resp.State == acp.UnstableAuthStateAuthenticated, resp.State == acp.UnstableAuthStateNotRequired:
		return SignedIn
	case resp.State == acp.UnstableAuthStateUnauthenticated:
		return SignedOut
	}
	return LoginUnknown
}

func (s *Session) readOptions(ctx context.Context) ([]acp.SessionConfigOption, error) {
	can := s.capabilities.SessionCapabilities
	if can.Options != nil {
		resp, err := s.conn.UnstableSessionOptions(ctx, acp.UnstableSessionOptionsRequest{Cwd: s.opts.WorkDir})
		if err == nil || isAuthRequired(err) {
			return resp.ConfigOptions, err
		}
	}
	resp, err := s.conn.NewSession(ctx, acp.NewSessionRequest{Cwd: s.opts.WorkDir, McpServers: []acp.McpServer{}})
	if err != nil {
		return nil, err
	}
	if can.Close != nil {
		_, closeErr := s.conn.CloseSession(ctx, acp.CloseSessionRequest{SessionId: resp.SessionId})
		err = errors.Join(err, closeErr)
	}
	if can.Delete != nil {
		_, deleteErr := s.conn.DeleteSession(ctx, acp.DeleteSessionRequest{SessionId: resp.SessionId})
		err = errors.Join(err, deleteErr)
	}
	return resp.ConfigOptions, err
}
