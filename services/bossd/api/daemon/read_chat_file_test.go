package server

import (
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/chatupload"
	"github.com/recurser/bossd/internal/domain"
)

type chatFileWorld struct {
	srv    *Server
	client *transcriptAgentClient
	dir    string
}

// newChatFileWorld is one chat whose person sent upload-1.png, on a computer
// that also keeps upload-2.png, sent in some other chat.
func newChatFileWorld(t *testing.T) chatFileWorld {
	t.Helper()
	uploads, err := chatupload.NewManager(filepath.Join(t.TempDir(), "uploads"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"upload-1.png": chatupload.MaxChunkBytes + 3, "upload-2.png": 5} {
		if err := os.WriteFile(filepath.Join(uploads.Dir(), name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client := &transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, Messages: []*pb.ChatMessage{
		{Role: "user", Kind: "text", Text: uploads.Path("upload-1.png") + " What is this?"},
		{Role: "assistant", Kind: "text", Text: "See " + uploads.Path("upload-2.png")},
	}}}
	srv := &Server{
		agentChats:   &chatStoreFake{chat: &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude"}},
		sessions:     &sessionStoreFake{sess: &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir()}},
		agentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		chatFiles:    chatFiles{reader: uploads},
	}
	return chatFileWorld{srv: srv, client: client, dir: uploads.Dir()}
}

func (w chatFileWorld) read(t *testing.T, name string, offset int64) (*pb.ChatFilePart, error) {
	t.Helper()
	resp, err := w.srv.ReadChatFile(t.Context(), connect.NewRequest(&pb.ReadChatFileRequest{SessionId: "s1", AgentSessionId: "agent-1", FileName: name, Offset: offset}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetPart(), nil
}

func TestReadChatFile_ReadsAFileInParts_Chat_AC545201(t *testing.T) {
	w := newChatFileWorld(t)
	first, err := w.read(t, "upload-1.png", 0)
	if err != nil {
		t.Fatal(err)
	}
	rest, err := w.read(t, "upload-1.png", int64(len(first.GetData())))
	if err != nil {
		t.Fatal(err)
	}
	if len(first.GetData()) != chatupload.MaxChunkBytes || len(rest.GetData()) != 3 || rest.GetTotalBytes() != chatupload.MaxChunkBytes+3 {
		t.Fatalf("parts of %d and %d bytes of %d", len(first.GetData()), len(rest.GetData()), rest.GetTotalBytes())
	}
	if w.client.calls != 1 {
		t.Fatalf("read the transcript %d times, want once", w.client.calls)
	}
}

// A file is another chat's until a person sends it in this one, whatever the
// agent wrote.
func TestReadChatFile_RefusesWhatTheChatWasNotSent_Chat_AC545202(t *testing.T) {
	w := newChatFileWorld(t)
	secret := filepath.Join(filepath.Dir(w.dir), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.client.resp.Messages = append(w.client.resp.Messages, &pb.ChatMessage{Role: "user", Kind: "text", Text: secret + " " + w.dir + "/../secret"})
	for _, name := range []string{"upload-2.png", "upload-3.png", "../secret", "secret", "upload-1"} {
		if _, err := w.read(t, name, 0); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v, want not found", name, err)
		}
	}
	_, err := w.srv.ReadChatFile(t.Context(), connect.NewRequest(&pb.ReadChatFileRequest{SessionId: "s2", AgentSessionId: "agent-1", FileName: "upload-1.png"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("another session's reader got %v, want not found", err)
	}
}
