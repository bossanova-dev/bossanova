package server

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// growingAgent serves a transcript a test adds to, and answers with its
// revision alone when that is the one asked with.
type growingAgent struct {
	agent.RunnerClient
	mu    sync.Mutex
	texts []string
	menu  *pb.ChatQuestion
	whole int
}

func (g *growingAgent) say(text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.texts = append(g.texts, text)
}

func (g *growingAgent) ask(menu *pb.ChatQuestion) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.menu = menu
}

func (g *growingAgent) ReadTranscript(_ context.Context, req *pb.ReadTranscriptRequest) (*pb.ReadTranscriptResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	revision := strings.Join(g.texts, "|")
	if revision == req.GetKnownRevision() {
		return &pb.ReadTranscriptResponse{Revision: revision}, nil
	}
	g.whole++
	resp := &pb.ReadTranscriptResponse{Exists: true, Revision: revision}
	for _, text := range g.texts[max(0, len(g.texts)-int(req.GetMaxMessages())):] {
		resp.Messages = append(resp.Messages, &pb.ChatMessage{Role: "assistant", Kind: "text", Text: text})
	}
	return resp, nil
}

func (g *growingAgent) ReadQuestionMenu(context.Context, *pb.ReadQuestionMenuRequest) (*pb.ReadQuestionMenuResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return &pb.ReadQuestionMenuResponse{Question: g.menu}, nil
}

func (g *growingAgent) HasQuestionPrompt(context.Context, *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	return &pb.HasQuestionPromptResponse{}, nil
}

func TestGetChatTranscript_WaitsAndAnswersWithOnlyWhatIsNew_Chat_AC555801(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := &growingAgent{texts: []string{"one", "two", "three"}}
		reader := &transcriptReader{t: t, server: &Server{
			agentChats:   &chatStoreFake{chat: &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude"}},
			sessions:     &sessionStoreFake{sess: &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir()}},
			agentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": chat}),
			chatTmux:     &fakeChatPane{live: true},
		}}
		reader.read(0)
		reader.holds("one two three")

		before := reader.revision
		if resp := reader.read(0); reader.revision != before || len(resp.GetMessages()) != 0 {
			t.Fatalf("an unchanged read = %v, want its revision alone", resp)
		}

		chat.whole = 0
		if resp := reader.readWhile(func() { chat.say("four") }); len(resp.GetMessages()) != 1 {
			t.Fatalf("%d messages travelled, want the new one alone", len(resp.GetMessages()))
		}
		reader.holds("two three four")
		if chat.whole != 2 {
			t.Fatalf("the transcript was read whole %d times, want only before and after it grew", chat.whole)
		}

		// A question is only on the terminal, and goes from there once answered.
		reader.readWhile(func() { chat.ask(pickColour) })
		reader.holds("two three four Pick a colour")
		reader.readWhile(func() { chat.ask(nil) })
		reader.holds("two three four")

		started := time.Now()
		if reader.read(time.Minute); time.Since(started) > transcriptWaitLimit {
			t.Fatalf("a read waited %s, longer than its relay does", time.Since(started))
		}
	})
}

// transcriptReader keeps a transcript as a client does.
type transcriptReader struct {
	t        *testing.T
	server   *Server
	held     []string
	revision string
}

// read asks for what is newer than what it holds, and applies it.
func (r *transcriptReader) read(wait time.Duration) *pb.GetChatTranscriptResponse {
	r.t.Helper()
	resp, err := r.server.GetChatTranscript(r.t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{
		AgentSessionId: "agent-1", MaxMessages: 3, ShouldIncludeActivity: true,
		KnownRevision: r.revision, MaxWaitMs: int32(wait.Milliseconds()),
	}))
	if err != nil {
		r.t.Error(err)
		return nil
	}
	if resp.Msg.GetRevision() != r.revision {
		from := int(resp.Msg.GetDroppedMessageCount())
		r.held = r.held[from : from+int(resp.Msg.GetKeptMessageCount())]
		for _, m := range resp.Msg.GetMessages() {
			r.held = append(r.held, m.GetText())
		}
	}
	r.revision = resp.Msg.GetRevision()
	return resp.Msg
}

// readWhile starts a read, and makes the change once it waits.
func (r *transcriptReader) readWhile(change func()) *pb.GetChatTranscriptResponse {
	r.t.Helper()
	answered := make(chan *pb.GetChatTranscriptResponse)
	go func() { answered <- r.read(10 * time.Second) }()
	synctest.Wait()
	change()
	return <-answered
}

func (r *transcriptReader) holds(texts string) {
	r.t.Helper()
	if got := strings.Join(r.held, " "); got != texts {
		r.t.Fatalf("the client holds %q, want %q", got, texts)
	}
}
