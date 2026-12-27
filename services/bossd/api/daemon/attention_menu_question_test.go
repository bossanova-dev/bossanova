package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

func TestAttentionMenuQuestion_Sessions_AC262001(t *testing.T) {
	approvalMenu := &pb.ChatQuestion{
		Id:      "agy-approval-1",
		Text:    "Allow creation of this file?",
		Kind:    "permission",
		Options: []string{"Yes, allow creation", "No, deny creation"},
	}

	cases := []struct {
		name      string
		newClient func() agent.RunnerClient
		pane      *fakeChatPane
		want      string
	}{
		{
			name: "menu on live pane",
			newClient: func() agent.RunnerClient {
				return &menuAgentClient{
					transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}},
					menu:                  approvalMenu,
				}
			},
			pane: &fakeChatPane{live: true, pane: "approval menu"},
			want: "“Allow creation of this file?”",
		},
		{
			name: "no menu",
			newClient: func() agent.RunnerClient {
				return &menuAgentClient{
					transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}},
					menu:                  nil,
				}
			},
			pane: &fakeChatPane{live: true, pane: "idle pane"},
			want: "“4”",
		},
		{
			name: "pane not live",
			newClient: func() agent.RunnerClient {
				return &menuAgentClient{
					transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}},
					menu:                  approvalMenu,
				}
			},
			pane: &fakeChatPane{live: false, pane: "approval menu"},
			want: "“4”",
		},
		{
			name: "runner without ReadQuestionMenu",
			newClient: func() agent.RunnerClient {
				return &transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}}
			},
			pane: &fakeChatPane{live: true, pane: "approval menu"},
			want: "“4”",
		},
		{
			name: "blank menu text",
			newClient: func() agent.RunnerClient {
				return &menuAgentClient{
					transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}},
					menu:                  &pb.ChatQuestion{Id: "agy-approval-blank", Text: "   "},
				}
			},
			pane: &fakeChatPane{live: true, pane: "approval menu"},
			want: "“4”",
		},
	}

	assertAttention := func(t *testing.T, surface string, got *pb.SessionAttention, wantSentence, wantChatID string) {
		t.Helper()
		if got.GetKind() != pb.AttentionKind_ATTENTION_KIND_QUESTION || got.GetSentence() != wantSentence || got.GetTargetChatId() != wantChatID {
			t.Fatalf("%s: attention = %v, want kind=QUESTION sentence=%q target_chat_id=%q", surface, got, wantSentence, wantChatID)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()

			row := &models.Session{ID: "s", RepoID: "r"}
			chat := &domain.AgentChat{ID: "c", SessionID: "s", AgentSessionID: "a", AgentName: "antigravity"}
			tracker := status.NewTracker()
			tracker.Update("a", pb.ChatStatus_CHAT_STATUS_QUESTION, at(10))
			s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, map[string][]*domain.AgentChat{"s": {chat}}, nil, tracker)
			s.sessions = &attentionSessionStore{row: row}
			s.agentChats = &chatStoreFake{chat: chat}
			s.agentClients = agent.NewClients(map[string]agent.RunnerClient{"antigravity": tc.newClient()})
			s.chatTmux = tc.pane

			p := SessionToProto(row)
			s.hydrateAttention(ctx, p, attentionDeps{row: row, chats: []*domain.AgentChat{chat}})
			assertAttention(t, "hydrateAttention", p.GetAttention(), tc.want, "a")

			sqlDB := setupServerTestDB(t)
			repos := db.NewRepoStore(sqlDB)
			sessions := db.NewSessionStore(sqlDB)
			chats := db.NewAgentChatStore(sqlDB)
			repo, err := repos.Create(ctx, db.CreateRepoParams{
				DisplayName:       "r",
				LocalPath:         "/tmp/r",
				OriginURL:         "https://github.com/acme/r.git",
				DefaultBaseBranch: "main",
				WorktreeBaseDir:   "/tmp/wt",
			})
			if err != nil {
				t.Fatalf("create repo: %v", err)
			}
			sess, err := sessions.Create(ctx, db.CreateSessionParams{
				RepoID:     repo.ID,
				Title:      "session",
				BranchName: "feature",
				BaseBranch: "main",
				AgentName:  "antigravity",
			})
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			if _, err := chats.Create(ctx, db.CreateAgentChatParams{
				SessionID:      sess.ID,
				AgentSessionID: "chat-1",
				AgentName:      "antigravity",
			}); err != nil {
				t.Fatalf("create chat: %v", err)
			}

			rpcTracker := status.NewTracker()
			rpcTracker.Update("chat-1", pb.ChatStatus_CHAT_STATUS_QUESTION, at(10))
			rpcServer := New(Config{
				Repos:      repos,
				Sessions:   sessions,
				AgentChats: chats,
				ChatStatus: rpcTracker,
			})
			rpcServer.agentClients = agent.NewClients(map[string]agent.RunnerClient{"antigravity": tc.newClient()})
			rpcServer.chatTmux = tc.pane

			listed, err := rpcServer.ListSessions(ctx, connect.NewRequest(&pb.ListSessionsRequest{}))
			if err != nil {
				t.Fatalf("ListSessions: %v", err)
			}
			assertAttention(t, "ListSessions", onlySession(t, listed.Msg.Sessions).GetAttention(), tc.want, "chat-1")

			rpcServer.attentionCache = attentionCache{}
			fetched, err := rpcServer.GetSession(ctx, connect.NewRequest(&pb.GetSessionRequest{Id: sess.ID}))
			if err != nil {
				t.Fatalf("GetSession: %v", err)
			}
			assertAttention(t, "GetSession", fetched.Msg.Session.GetAttention(), tc.want, "chat-1")
		})
	}
}

func TestAttentionMenuQuestionCache(t *testing.T) {
	row := &models.Session{ID: "s", RepoID: "r"}
	chat := &domain.AgentChat{ID: "c", SessionID: "s", AgentSessionID: "a", AgentName: "antigravity"}
	tracker := status.NewTracker()
	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_QUESTION, at(10))
	s := newListSessionsDisplayStatusTestServer([]*models.Session{row}, map[string][]*domain.AgentChat{"s": {chat}}, nil, tracker)
	s.sessions = &attentionSessionStore{row: row}
	s.agentChats = &chatStoreFake{chat: chat}
	client := &menuAgentClient{
		transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, FinalAssistantText: "4"}},
		menu:                  &pb.ChatQuestion{Id: "agy-approval-1", Text: "Allow creation of this file?"},
	}
	s.agentClients = agent.NewClients(map[string]agent.RunnerClient{"antigravity": client})
	s.chatTmux = &fakeChatPane{live: true, pane: "approval menu"}

	for range 2 {
		p := SessionToProto(row)
		s.hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: []*domain.AgentChat{chat}})
		if got := p.GetAttention(); got.GetKind() != pb.AttentionKind_ATTENTION_KIND_QUESTION || got.GetSentence() != "“Allow creation of this file?”" || got.GetTargetChatId() != "a" {
			t.Fatalf("attention = %v", got)
		}
	}
	if client.calls != 1 || len(client.read) != 1 {
		t.Fatalf("transcript reads=%d menu reads=%d; want 1 and 1", client.calls, len(client.read))
	}

	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_WORKING, at(11))
	tracker.Update("a", pb.ChatStatus_CHAT_STATUS_QUESTION, at(12))
	client.menu = &pb.ChatQuestion{Id: "agy-approval-2", Text: "Allow running this command?"}
	p := SessionToProto(row)
	s.hydrateAttention(context.Background(), p, attentionDeps{row: row, chats: []*domain.AgentChat{chat}})
	if got := p.GetAttention().GetSentence(); got != "“Allow running this command?”" || client.calls != 2 || len(client.read) != 2 {
		t.Fatalf("updated question sentence=%q transcript reads=%d menu reads=%d", got, client.calls, len(client.read))
	}
}
