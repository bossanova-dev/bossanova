package main

import (
	"maps"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/recurser/bossalib/contract/plugin/agentsession"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// grokReadyMarker opens the composer line. Earlier user turns in the
// scrollback start with it too, so the host reads the bottom-most one.
const grokReadyMarker = "❯"

// buildInteractiveCommand renders the tmux argv:
//
//	env <launch env> grok --minimal --trust (-s|--resume) <id> [flags] [--rules <context>] [-- <input>]
//
// --minimal draws in the scrollback with an unboxed composer, which is what the
// pane readers and the tmux submit check expect; the full-screen mode draws its
// own window. Bossanova chooses the session id, so a chat is bound to its
// transcript from the start.
func (r *Runner) buildInteractiveCommand(store grokStore, req *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	args := []string{"env"}
	env := maps.Clone(launchEnv)
	maps.Copy(env, interactiveEnv)
	for _, key := range slices.Sorted(maps.Keys(env)) {
		args = append(args, key+"="+env[key])
	}
	args = append(args, "grok", "--minimal", "--trust")
	args = append(args, sessionArgs(store, req.GetSessionId(), req.GetResume())...)
	args = append(args, r.sessionFlags(req.GetModel(), req.GetEffort(), req.GetWorktreePath(), req.GetUnattendedPermissionPolicy())...)
	if context := req.GetAppendSystemPrompt(); strings.TrimSpace(context) != "" {
		args = append(args, "--rules", context)
	}

	input := initialInput(req)
	if input != "" {
		args = append(args, "--")
	}
	argv, err := loginshell.WrapInitialInput(r.loginShell, loginshell.Flags(r.loginShell), args, input, req.GetInitialInputPath())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "write initial input: %v", err)
	}
	return &bossanovav1.BuildInteractiveCommandResponse{
		Argv:                            argv,
		ReadyMarker:                     grokReadyMarker,
		CommandPrefix:                   "/",
		ConsumesInitialInput:            input != "",
		AppendSystemPromptSupport:       bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV,
		CanConfirmDelivery:              input != "",
		CanConfirmDeliveryViaTranscript: input != "",
	}, nil
}

// sessionArgs names the session a launch uses. Grok writes a session's folder
// when it starts, before any turn, and then refuses -s for that id, so a chat
// opened without a prompt and started again must be resumed.
func sessionArgs(store grokStore, id string, resume bool) []string {
	if id == "" {
		return nil
	}
	if resume || store.sessionExists(id) {
		return []string{"--resume", id}
	}
	if !agentsession.IsCanonicalUUID(id) {
		return nil
	}
	return []string{"--session-id", id}
}

// initialInput is the first turn, or "" for a chat that opens idle. A boss
// command is a skill, which Grok runs from a leading slash.
func initialInput(req *bossanovav1.BuildInteractiveCommandRequest) string {
	if command := req.GetInitialCommand(); command != "" {
		return "/" + strings.TrimLeft(command, "/$")
	}
	return req.GetInitialPrompt()
}
