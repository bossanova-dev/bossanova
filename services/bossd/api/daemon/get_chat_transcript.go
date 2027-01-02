package server

import (
	"context"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// GetChatTranscript reads a chat's conversation by routing to the owning agent
// plugin's ReadTranscript RPC. It resolves the owning agent + worktree from the
// agent_chats row when one exists; when it does not (e.g. a freshly created
// headless run whose row hasn't been created/propagated yet) it falls back to
// the session, which carries the same agent_session_id and worktree. The
// fallback requires a session_id (the ownership scope) and an exact
// agent_session_id match, so it cannot read a chat the caller didn't scope.
//
// A structured read (should_include_activity) also ends on the question the
// chat's terminal menu shows, when the transcript does not already: Claude
// Code records a question tool call only once it is answered, so while its
// menu waits the pane is the only record of it (withMenuQuestion).
//
// A read that names the answer its caller holds waits here until there is
// something newer (transcript_changes.go).
func (s *Server) GetChatTranscript(ctx context.Context, req *connect.Request[pb.GetChatTranscriptRequest]) (*connect.Response[pb.GetChatTranscriptResponse], error) {
	return s.transcripts.next(ctx, req.Msg, func(last *lastPluginRead) (*connect.Response[pb.GetChatTranscriptResponse], error) {
		return s.wholeTranscript(ctx, req, last)
	})
}

// wholeTranscript reads all of what a transcript answer holds, once.
func (s *Server) wholeTranscript(ctx context.Context, req *connect.Request[pb.GetChatTranscriptRequest], last *lastPluginRead) (*connect.Response[pb.GetChatTranscriptResponse], error) {
	read, err := s.transcriptOfAllAgents(ctx, req.Msg, last)
	if err != nil {
		return nil, err
	}
	resp, source := read.resp, read.source
	if req.Msg.GetAgentTurnsId() != "" {
		return resp, nil
	}
	if req.Msg.GetShouldIncludeActivity() {
		s.withMenuQuestion(ctx, resp.Msg, source)
	}
	s.withHeldReplies(ctx, resp.Msg, req.Msg.GetAgentSessionId())
	s.withAgentOptions(ctx, resp.Msg, source.chat)
	return resp, nil
}

// transcriptSource is where a chat's transcript was read: the agent's runner
// and the chat's tmux session, which shows any question menu it waits on.
type transcriptSource struct {
	client   agent.RunnerClient
	tmuxName string
	workDir  string
	// agentSessionID is the id the transcript goes by.
	agentSessionID string
	// chat is nil for a run that has no row yet.
	chat *domain.AgentChat
	// hasPersonTurns is ReadTranscriptResponse.has_person_turns.
	hasPersonTurns bool
}

func (s *Server) readChatTranscript(ctx context.Context, req *connect.Request[pb.GetChatTranscriptRequest], last *lastPluginRead) (*connect.Response[pb.GetChatTranscriptResponse], transcriptSource, error) {
	agentSessionID := req.Msg.GetAgentSessionId()

	var (
		worktreePath string
		agentName    string
		// providerSessionID is codex's own rollout UUID (or another provider's
		// resume id), tracked separately from the caller-supplied
		// agent_session_id. Hoisted out of the chat-row branch so the read
		// fallback below can retry ReadTranscript keyed by it on a miss.
		providerSessionID string
		tmuxName          string
	)

	chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err == nil && chat != nil {
		if chat.ProviderSessionID != nil {
			providerSessionID = *chat.ProviderSessionID
		}
		if reqID := req.Msg.GetSessionId(); reqID != "" && chat.SessionID != reqID {
			return nil, transcriptSource{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat %s not found in session %s", agentSessionID, reqID))
		}
		sess, serr := s.sessions.Get(ctx, chat.SessionID)
		if serr != nil || sess == nil {
			return nil, transcriptSource{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("session not found for chat %s", agentSessionID))
		}
		worktreePath = sess.WorktreePath
		agentName = chat.AgentName
		tmuxName = chatTmuxName(chat, sess.RepoID)
	} else {
		// No agent_chats row — fall back to the session. Requires session_id
		// (ownership scope) and an exact agent_session_id match.
		reqID := req.Msg.GetSessionId()
		if reqID == "" {
			return nil, transcriptSource{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat not found: %s", agentSessionID))
		}
		sess, serr := s.sessions.Get(ctx, reqID)
		if serr != nil || sess == nil || sess.AgentSessionID == nil || *sess.AgentSessionID != agentSessionID {
			return nil, transcriptSource{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat not found: %s", agentSessionID))
		}
		worktreePath = sess.WorktreePath
		agentName = sess.AgentName
		tmuxName = domain.ChatSessionName(sess.RepoID, agentSessionID)
	}

	if agentName == "" {
		agentName = defaultLegacyAgent
	}
	client, ok := s.agentClients.Lookup(agentName)
	if !ok {
		return nil, transcriptSource{}, connect.NewError(connect.CodeFailedPrecondition, agent.RunnerNotLoaded(agentName, s.agentClients))
	}

	source := transcriptSource{client: client, tmuxName: tmuxName, workDir: worktreePath, agentSessionID: agentSessionID, chat: chat}
	pluginResp, err := last.read(ctx, client, &pb.ReadTranscriptRequest{
		WorkDir:               worktreePath,
		AgentSessionId:        agentSessionID,
		MaxMessages:           req.Msg.GetMaxMessages(),
		ShouldIncludeActivity: req.Msg.GetShouldIncludeActivity(),
		ShouldFoldAgentTurns:  req.Msg.GetShouldFoldAgentTurns(),
		AgentTurnsId:          req.Msg.GetAgentTurnsId(),
		HasPersonTurns:        last.hasPersonTurns,
	})
	if err != nil {
		return nil, transcriptSource{}, connect.NewError(connect.CodeInternal, fmt.Errorf("read transcript: %w", err))
	}
	if pluginResp.GetExists() {
		source.hasPersonTurns = pluginResp.GetHasPersonTurns()
		return transcriptResponse(pluginResp, ""), source, nil
	}
	if providerSessionID == "" {
		providerSessionID = s.bindProviderSessionOnRead(ctx, chat, worktreePath, tmuxName)
	}

	// Primary read (keyed by agent_session_id) missed. Agents like codex mint
	// their own rollout UUID at boot and key the on-disk transcript by it, so a
	// record_chat chat whose caller-supplied agent_session_id differs from that
	// UUID misses here. The daemon persists the rollout UUID as
	// chat.ProviderSessionID; retry once keyed by it when it differs from the
	// agent_session_id (avoid a redundant identical glob). claude launches with
	// --session-id <agent_session_id>, so its ids coincide and it never retries.
	if providerSessionID != "" && providerSessionID != agentSessionID {
		source.agentSessionID = providerSessionID
		retryResp, retryErr := last.read(ctx, client, &pb.ReadTranscriptRequest{
			WorkDir:               worktreePath,
			AgentSessionId:        providerSessionID,
			MaxMessages:           req.Msg.GetMaxMessages(),
			ShouldIncludeActivity: req.Msg.GetShouldIncludeActivity(),
			ShouldFoldAgentTurns:  req.Msg.GetShouldFoldAgentTurns(),
			AgentTurnsId:          req.Msg.GetAgentTurnsId(),
			HasPersonTurns:        last.hasPersonTurns,
		})
		if retryErr != nil {
			return nil, transcriptSource{}, connect.NewError(connect.CodeInternal, fmt.Errorf("read transcript by provider session id: %w", retryErr))
		}
		if retryResp.GetExists() {
			source.hasPersonTurns = retryResp.GetHasPersonTurns()
			return transcriptResponse(retryResp, ""), source, nil
		}
		// Provider id known but the rollout file is still absent on disk.
		return transcriptResponse(retryResp, "transcript not found on disk"), source, nil
	}

	// Genuine miss with no usable provider id to retry. Fail loud with a reason
	// so callers never see a bare {} that reads like "no messages yet".
	reason := "transcript not found"
	if chat != nil {
		// A chat row exists but the transcript is not readable yet. Keep the
		// wording agent-accurate: only codex mints a separate rollout UUID that
		// the async discovery races the read to persist; claude keys its
		// transcript by the agent_session_id and never has a "rollout".
		reason = "transcript not yet available for this chat"
		if chat.AgentName == "codex" {
			reason = "codex rollout not yet discovered for this chat"
		}
	}
	return transcriptResponse(pluginResp, reason), source, nil
}

// transcriptResponse builds a GetChatTranscriptResponse from a plugin
// ReadTranscript reply, attaching reason (empty on a hit).
func transcriptResponse(pluginResp *pb.ReadTranscriptResponse, reason string) *connect.Response[pb.GetChatTranscriptResponse] {
	return connect.NewResponse(&pb.GetChatTranscriptResponse{
		// Its own list: withMenuQuestion changes it, and a waiting read asks again.
		Messages:           slices.Clone(pluginResp.GetMessages()),
		FinalAssistantText: pluginResp.GetFinalAssistantText(),
		Exists:             pluginResp.GetExists(),
		Reason:             reason,
		HasAgentTurns:      pluginResp.GetHasAgentTurns(),
	})
}

type questionMenuReader interface {
	ReadQuestionMenu(context.Context, *pb.ReadQuestionMenuRequest) (*pb.ReadQuestionMenuResponse, error)
}

// sourcePane captures the terminal of a chat that is running.
func (s *Server) sourcePane(ctx context.Context, source transcriptSource) (string, bool) {
	chatPane, isPane := s.chatTmux.(ChatPane)
	if !isPane || source.tmuxName == "" || !chatPane.HasSession(ctx, source.tmuxName) {
		return "", false
	}
	pane, err := chatPane.CapturePane(ctx, source.tmuxName)
	return pane, err == nil
}

func (s *Server) menuQuestion(ctx context.Context, source transcriptSource) *pb.ChatQuestion {
	reader, ok := source.client.(questionMenuReader)
	if !ok {
		return nil
	}
	pane, ok := s.sourcePane(ctx, source)
	if !ok {
		return nil
	}
	read, err := reader.ReadQuestionMenu(ctx, &pb.ReadQuestionMenuRequest{
		PaneContent:    []byte(pane),
		WorkDir:        source.workDir,
		AgentSessionId: source.agentSessionID,
	})
	if err != nil {
		return nil
	}
	return read.GetQuestion()
}

// withMenuQuestion ends resp on the question the chat's terminal menu shows.
// When resp already ends on that question, the menu's reading replaces the
// transcript's: the pane is what an answer is planned against, so it says
// whether the question can be answered from here and what is ticked or typed.
// A prompt no reader knows is shown as its terminal draws it (unreadPrompt).
// The terminal is read whether or not a transcript was found, since a prompt
// can be waiting before the agent has recorded anything.
// Best effort: a chat that is not running, an agent with no question menu, or
// a pane that cannot be read leaves resp as the transcript has it.
func (s *Server) withMenuQuestion(ctx context.Context, resp *pb.GetChatTranscriptResponse, source transcriptSource) {
	question := s.menuQuestion(ctx, source)
	if question == nil && !endsOnQuestion(resp.GetMessages()) {
		question = s.unreadPrompt(ctx, source)
	}
	if question == nil {
		return
	}
	if n := len(resp.GetMessages()); n > 0 && resp.GetMessages()[n-1].GetQuestion().GetId() == question.GetId() {
		asked := proto.CloneOf(resp.GetMessages()[n-1])
		asked.Question = question
		resp.Messages[n-1] = asked
		return
	}
	resp.Messages = append(resp.Messages, &pb.ChatMessage{
		Role: "assistant", Kind: "question", Text: question.GetText(),
		Timestamp: time.Now().UTC().Format(time.RFC3339), Question: question,
	})
}
