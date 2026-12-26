package home

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/boss/internal/auth"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestHomeLogoutSaysWhenTheSessionTokenWasNotRevoked follows a logout to the
// daemon's answer: when the daemon could not revoke the session token the board
// says so, and the notice goes once someone is signed in again.
func TestHomeLogoutSaysWhenTheSessionTokenWasNotRevoked(t *testing.T) {
	for _, hasUnrevoked := range []bool{true, false} {
		t.Run(fmt.Sprintf("unrevoked=%t", hasUnrevoked), func(t *testing.T) {
			h := Model{
				Ctx: context.Background(),
				Client: &stubClient{notifyAuthChange: func(context.Context, string) (*pb.NotifyAuthChangeResponse, error) {
					return &pb.NotifyAuthChangeResponse{HasUnrevokedSessionToken: hasUnrevoked}, nil
				}},
				authMgr:       auth.NewManager(&countingLogoutTokenStore{}, auth.Config{}),
				Sessions:      []*pb.Session{},
				RepoCount:     1,
				LoggedIn:      true,
				LoggedInEmail: "dev@example.com",
				Width:         100,
			}
			shown := func() bool {
				return strings.Contains(strings.Join(strings.Fields(ansi.Strip(h.View().Content)), " "), auth.UnrevokedSessionTokenMessage)
			}

			updated, _ := h.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
			h = updated.(Model)
			updated, cmd := h.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			h = updated.(Model)
			updated, notify := h.Update(cmd())
			h = updated.(Model)
			if notify == nil {
				t.Fatal("successful logout did not schedule NotifyAuthChange")
			}
			if msg := notify(); msg != nil {
				updated, _ = h.Update(msg)
				h = updated.(Model)
			}
			if got := shown(); got != hasUnrevoked {
				t.Fatalf("notice shown = %t, want %t; view: %s", got, hasUnrevoked, h.View().Content)
			}

			updated, _ = h.Update(AuthStatusMsg{Generation: h.AuthStatusGeneration, LoggedIn: true, Email: "dev@example.com"})
			h = updated.(Model)
			if shown() {
				t.Fatalf("notice still shown while signed in: %s", h.View().Content)
			}
		})
	}
}
