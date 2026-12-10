package server

import (
	"context"
	"os/exec"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/adapter/tmux"
)

const (
	questionMenuPane = "☐ Colour\n\nPick a colour\n\n❯ 1. Red\n  2. Green\n  3. Type something.\n  4. Chat about this\n\nEnter to select · ↑/↓ to navigate · Esc to cancel\n"
	composerPane     = "⏺ User declined to answer questions\n\n❯ \n"
)

// menuPaneClient reads a pane as a modal menu of kind while it shows
// questionMenuPane, and as a free composer otherwise.
type menuPaneClient struct {
	modalProbeClient
	kind string
}

func (c *menuPaneClient) HasQuestionPrompt(_ context.Context, req *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	shown := string(req.GetPaneContent()) == questionMenuPane
	return &pb.HasQuestionPromptResponse{HasPrompt: shown, BlocksInput: shown}, nil
}

func (c *menuPaneClient) ReadQuestionMenu(_ context.Context, req *pb.ReadQuestionMenuRequest) (*pb.ReadQuestionMenuResponse, error) {
	if string(req.GetPaneContent()) != questionMenuPane {
		return &pb.ReadQuestionMenuResponse{}, nil
	}
	return &pb.ReadQuestionMenuResponse{Question: &pb.ChatQuestion{Id: "menu-colour", Kind: c.kind, Text: "Pick a colour", Options: []string{"Red", "Green"}, IsAnswerable: true}}, nil
}

// escapablePane shows questionMenuPane until Escape is sent, then
// composerPane, and records each tmux call in order.
type escapablePane struct {
	mu    sync.Mutex
	pane  string
	calls [][]string
}

func (p *escapablePane) factory(ctx context.Context, _ string, args ...string) *exec.Cmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, args)
	if len(args) == 0 {
		return exec.CommandContext(ctx, "true")
	}
	switch {
	case args[0] == "capture-pane":
		return exec.CommandContext(ctx, "printf", "%s", p.pane)
	case args[0] == "send-keys" && slices.Contains(args, "Escape"):
		p.pane = composerPane
	}
	return exec.CommandContext(ctx, "true")
}

// escapeAndDelivery reports whether Escape was sent and whether text was
// delivered after it.
func (p *escapablePane) escapeAndDelivery() (escaped, deliveredAfter bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, args := range p.calls {
		switch {
		case args[0] == "send-keys" && slices.Contains(args, "Escape"):
			escaped = true
		case escaped && slices.Contains([]string{"send-keys", "load-buffer", "paste-buffer"}, args[0]):
			deliveredAfter = true
		}
	}
	return escaped, deliveredAfter
}

func sendWhileMenuShows(t *testing.T, kind string) (*escapablePane, error) {
	t.Helper()
	pane := &escapablePane{pane: questionMenuPane}
	s := newModalTestServer(t, &menuPaneClient{kind: kind}, tmux.CommandFactory(pane.factory))
	_, err := s.SendChatMessage(t.Context(), connect.NewRequest(&pb.SendChatMessageRequest{
		AgentSessionId: "agent-1",
		Message:        "look at this instead",
		Submit:         true,
	}))
	return pane, err
}

func TestSendChatMessage_DeclinesAQuestionMenuThenDelivers(t *testing.T) {
	pane, err := sendWhileMenuShows(t, questionKind)
	if err != nil {
		t.Fatalf("send while a question menu shows: %v", err)
	}
	escaped, delivered := pane.escapeAndDelivery()
	if !escaped || !delivered {
		t.Fatalf("escaped=%v delivered after=%v, want the menu declined and then the message typed; tmux ran %v", escaped, delivered, pane.calls)
	}
}

func TestSendChatMessage_LeavesAPermissionPromptAlone(t *testing.T) {
	pane, err := sendWhileMenuShows(t, "permission")
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want the modal refusal for a permission prompt", err)
	}
	if escaped, _ := pane.escapeAndDelivery(); escaped {
		t.Fatalf("Escape was sent to a permission prompt; tmux ran %v", pane.calls)
	}
}
