package status

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/statusdetect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

func statusdetectPaneFixture(t *testing.T, name string) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("cannot locate fixture %s", name)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filename), "../../../../lib/bossalib/contract/plugin/statusdetect/testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func seedAgedCapture(poller *TmuxStatusPoller, pane string, changed time.Time) {
	normalized, _ := statusdetect.NormalizeSpinner([]byte(pane))
	poller.prevCaptures["background-hold-chat"] = captureEntry{
		content:       pane,
		at:            changed,
		normalized:    string(normalized),
		substantiveAt: changed,
	}
}

func TestTmuxStatusPoller_ChatPicker_AC281601_WaitingOnSubagent(t *testing.T) {
	pane := statusdetectPaneFixture(t, "claude_waiting_on_subagent_plain.txt")
	const id = "background-hold-chat"

	t.Run("static past 15m stays working with no hold", func(t *testing.T) {
		poller, tracker := newBackgroundHoldPoller(t, pane)
		seedAgedCapture(poller, pane, time.Now().Add(-(BackgroundWorkHoldMax + time.Hour)))
		poller.pollOnce(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Fatalf("waiting-on-subagent pane: %+v, want WORKING", entry)
		}
		if until := tracker.BackgroundHold(id); !until.IsZero() {
			t.Fatalf("waiting-on-subagent pane unexpectedly held until %v", until)
		}
		if phase := tracker.DisplayPhase(id); phase != "" {
			t.Fatalf("waiting-on-subagent pane DisplayPhase = %q, want empty", phase)
		}
	})

	t.Run("bootstrap seeds working with no hold", func(t *testing.T) {
		poller, tracker := newBackgroundHoldPoller(t, pane)
		poller.Bootstrap(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Fatalf("bootstrap waiting-on-subagent: %+v, want WORKING", entry)
		}
		if until := tracker.BackgroundHold(id); !until.IsZero() {
			t.Fatalf("bootstrap waiting-on-subagent unexpectedly held until %v", until)
		}
		if phase := tracker.DisplayPhase(id); phase != "" {
			t.Fatalf("bootstrap waiting-on-subagent DisplayPhase = %q, want empty", phase)
		}
	})

	t.Run("retired by completed-turn summary or API error banner below row", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			suffix string
		}{
			{"completed turn summary", "\n✻ Worked for 3m 2s\n"},
			{"API error banner", "\n⏺ API Error: Connection lost mid-response. The response above may be incomplete.\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				retired := pane + tc.suffix
				poller, tracker := newBackgroundHoldPoller(t, retired)
				seedAgedCapture(poller, retired, time.Now().Add(-2*IdleThreshold))
				poller.pollOnce(context.Background())

				if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
					t.Fatalf("%s: %+v, want IDLE", tc.name, entry)
				}
				if until := tracker.BackgroundHold(id); !until.IsZero() {
					t.Fatalf("%s: unexpectedly held until %v", tc.name, until)
				}
			})
		}
	})
}

func TestTmuxStatusPoller_ChatPicker_AC281602_BackgroundTasksRow(t *testing.T) {
	pane := statusdetectPaneFixture(t, "claude_background_tasks_plain.txt")
	const id = "background-hold-chat"

	t.Run("static past 15m slides hold and stays working without stalling", func(t *testing.T) {
		poller, tracker := newBackgroundHoldPoller(t, pane)
		changed := time.Now().Add(-(BackgroundWorkHoldMax + time.Hour))
		seedAgedCapture(poller, pane, changed)
		before := time.Now()
		poller.pollOnce(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Fatalf("background-tasks pane: %+v, want WORKING", entry)
		}
		until := tracker.BackgroundHold(id)
		if until.IsZero() || !until.After(before) {
			t.Fatalf("background-tasks hold = %v, want active deadline after %v", until, before)
		}
		if phase := tracker.DisplayPhase(id); !strings.HasPrefix(phase, "background ≤") {
			t.Fatalf("DisplayPhase = %q, want background ≤<N>m prefix", phase)
		}
		if tracker.Stalled(id) {
			t.Fatal("background-tasks chat judged stalled")
		}
	})

	t.Run("bootstrap seeds working with active hold", func(t *testing.T) {
		poller, tracker := newBackgroundHoldPoller(t, pane)
		before := time.Now()
		poller.Bootstrap(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Fatalf("bootstrap background-tasks: %+v, want WORKING", entry)
		}
		until := tracker.BackgroundHold(id)
		if until.IsZero() || !until.After(before) {
			t.Fatalf("bootstrap hold = %v, want active deadline after %v", until, before)
		}
		if phase := tracker.DisplayPhase(id); !strings.HasPrefix(phase, "background ≤") {
			t.Fatalf("bootstrap DisplayPhase = %q, want background ≤<N>m prefix", phase)
		}
	})

	t.Run("inline statusline background-tasks row slides hold in pollOnce and bootstrap", func(t *testing.T) {
		inlinePane := strings.Replace(
			pane,
			"  · 2 background tasks · ↓ to manage\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← 1 agent\n",
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · PR #2068 · 2 background tasks · ↓ to manage · ← 1 agent          ◐ medium · /effort\n",
			1,
		)
		if inlinePane == pane {
			t.Fatal("replacement did not modify fixture")
		}
		for _, bootstrap := range []bool{false, true} {
			poller, tracker := newBackgroundHoldPoller(t, inlinePane)
			before := time.Now()
			if bootstrap {
				poller.Bootstrap(context.Background())
			} else {
				seedAgedCapture(poller, inlinePane, time.Now().Add(-(BackgroundWorkHoldMax + time.Hour)))
				poller.pollOnce(context.Background())
			}
			if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
				t.Fatalf("bootstrap=%v inline statusline pane: %+v, want WORKING", bootstrap, entry)
			}
			if until := tracker.BackgroundHold(id); until.IsZero() || !until.After(before) {
				t.Fatalf("bootstrap=%v inline statusline hold = %v, want active deadline after %v", bootstrap, until, before)
			}
		}
	})

	t.Run("frozen backgrounded-agent transcript row and agent statusline get no hold", func(t *testing.T) {
		frozenPane := "" +
			"⏺ Finished the turn.\n" +
			"  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)\n" +
			"\n" +
			"✻ Sautéed for 4m 54s · done 6:21 PM\n" +
			"────────────────────────────────────────\n" +
			"❯ \n" +
			"────────────────────────────────────────\n" +
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← 1 agent\n"
		poller, tracker := newBackgroundHoldPoller(t, frozenPane)
		seedAgedCapture(poller, frozenPane, time.Now().Add(-2*IdleThreshold))
		poller.pollOnce(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
			t.Fatalf("frozen backgrounded-agent pane: %+v, want IDLE", entry)
		}
		if until := tracker.BackgroundHold(id); !until.IsZero() {
			t.Fatalf("frozen backgrounded-agent pane unexpectedly held until %v", until)
		}
	})

	t.Run("quiet pane with no background footer still reads idle", func(t *testing.T) {
		poller, tracker := newBackgroundHoldPoller(t, idleOverBackgroundAgentPane)
		seedAgedCapture(poller, idleOverBackgroundAgentPane, time.Now().Add(-2*IdleThreshold))
		poller.pollOnce(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
			t.Fatalf("quiet pane: %+v, want IDLE", entry)
		}
		if until := tracker.BackgroundHold(id); !until.IsZero() {
			t.Fatalf("quiet pane unexpectedly held until %v", until)
		}
	})

	t.Run("non-claude and pluginless chats ignore claude background-tasks row", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			agent   string
			clients *agent.Clients
		}{
			{"codex chat", "codex", agent.NewClients(map[string]agent.RunnerClient{"codex": &codexNoWorkingIndicatorClient{}})},
			{"missing plugin", "claude", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tmuxName := "boss-" + id
				for _, bootstrap := range []bool{false, true} {
					tracker := NewTracker()
					store := &mockChatStore{chats: map[string]*domain.AgentChat{
						id: {AgentSessionID: id, AgentName: tc.agent, TmuxSessionName: &tmuxName},
					}}
					factory := &mockTmuxFactory{
						sessions: map[string]bool{tmuxName: true},
						captures: map[string]string{tmuxName: pane},
					}
					poller := NewTmuxStatusPoller(tracker, store, nil, tmux.NewClient(tmux.WithCommandFactory(factory.factory)), tc.clients, zerolog.Nop())
					if bootstrap {
						poller.Bootstrap(context.Background())
					} else {
						seedAgedCapture(poller, pane, time.Now().Add(-2*IdleThreshold))
						poller.pollOnce(context.Background())
					}
					if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
						t.Fatalf("bootstrap=%v: %+v, want IDLE", bootstrap, entry)
					}
					if until := tracker.BackgroundHold(id); !until.IsZero() {
						t.Fatalf("bootstrap=%v: unexpectedly held until %v", bootstrap, until)
					}
				}
			})
		}
	})

	t.Run("goes idle once background-tasks row disappears", func(t *testing.T) {
		tmuxName := "boss-" + id
		tracker := NewTracker()
		store := &mockChatStore{chats: map[string]*domain.AgentChat{
			id: {AgentSessionID: id, AgentName: "claude", TmuxSessionName: &tmuxName},
		}}
		factory := &mockTmuxFactory{
			sessions: map[string]bool{tmuxName: true},
			captures: map[string]string{tmuxName: pane},
		}
		poller := NewTmuxStatusPoller(tracker, store, nil, tmux.NewClient(tmux.WithCommandFactory(factory.factory)),
			agent.NewClients(map[string]agent.RunnerClient{"claude": &claudeFakeClient{}}), zerolog.Nop())

		seedAgedCapture(poller, pane, time.Now().Add(-(BackgroundWorkHoldMax + time.Hour)))
		poller.pollOnce(context.Background())
		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING || tracker.BackgroundHold(id).IsZero() {
			t.Fatalf("before row disappears: %+v, hold %v", entry, tracker.BackgroundHold(id))
		}

		factory.captures[tmuxName] = idleOverBackgroundAgentPane
		poller.pollOnce(context.Background())
		if !tracker.BackgroundHold(id).IsZero() {
			t.Fatalf("hold did not clear when row disappeared: %v", tracker.BackgroundHold(id))
		}

		seedAgedCapture(poller, idleOverBackgroundAgentPane, time.Now().Add(-2*IdleThreshold))
		poller.pollOnce(context.Background())
		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
			t.Fatalf("after row disappeared and went quiet: %+v, want IDLE", entry)
		}
		if !tracker.BackgroundHold(id).IsZero() {
			t.Fatalf("hold remained after going idle: %v", tracker.BackgroundHold(id))
		}
	})
}

func TestTmuxStatusPoller_ChatPicker_AC281603_PermissionMenusWithBackgroundTasks(t *testing.T) {
	const id = "background-hold-chat"
	fixtures := []struct {
		name string
		file string
	}{
		{"numbered permission menu", "claude_permission_menu_background_tasks_plain.txt"},
		{"boxed approval menu", "claude_approval_menu_background_tasks_plain.txt"},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			pane := statusdetectPaneFixture(t, fx.file)

			t.Run("pollOnce static pane", func(t *testing.T) {
				poller, tracker := newBackgroundHoldPoller(t, pane)
				seedAgedCapture(poller, pane, time.Now().Add(-2*IdleThreshold))
				poller.pollOnce(context.Background())

				if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
					t.Fatalf("%s pollOnce: %+v, want QUESTION", fx.name, entry)
				}
				if !tracker.BackgroundHold(id).IsZero() {
					t.Fatalf("%s pollOnce unexpectedly held: %v", fx.name, tracker.BackgroundHold(id))
				}
			})

			t.Run("bootstrap", func(t *testing.T) {
				poller, tracker := newBackgroundHoldPoller(t, pane)
				poller.Bootstrap(context.Background())

				if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
					t.Fatalf("%s bootstrap: %+v, want QUESTION", fx.name, entry)
				}
			})
		})
	}

	t.Run("inline statusline under permission menus reads as question", func(t *testing.T) {
		inlineRow := "⏵⏵ bypass permissions on (shift+tab to cycle) · PR #2068 · 2 background tasks · ↓ to manage · ← 1 agent          ◐ medium · /effort"
		for _, fx := range fixtures {
			pane := statusdetectPaneFixture(t, fx.file)
			inlinePane := strings.Replace(pane, "· 2 background tasks · ↓ to manage", inlineRow, 1)
			if inlinePane == pane {
				t.Fatalf("%s: replacement did not modify fixture", fx.name)
			}
			poller, tracker := newBackgroundHoldPoller(t, inlinePane)
			seedAgedCapture(poller, inlinePane, time.Now().Add(-2*IdleThreshold))
			poller.pollOnce(context.Background())

			if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_QUESTION {
				t.Fatalf("%s inline statusline: %+v, want QUESTION", fx.name, entry)
			}
		}
	})

	t.Run("live spinner under numbered options is not a question", func(t *testing.T) {
		numbered := statusdetectPaneFixture(t, "claude_permission_menu_background_tasks_plain.txt")
		spinnerPane := strings.Replace(numbered, "· 2 background tasks · ↓ to manage", "· Thinking… (12s)", 1)
		if spinnerPane == numbered {
			t.Fatal("replacement did not modify fixture")
		}
		poller, tracker := newBackgroundHoldPoller(t, spinnerPane)
		seedAgedCapture(poller, spinnerPane, time.Now().Add(-2*IdleThreshold))
		poller.pollOnce(context.Background())

		if entry := tracker.Get(id); entry == nil || entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION {
			t.Fatalf("spinner under options: %+v, must not be QUESTION", entry)
		}
	})
}

func TestTmuxStatusPoller_ChatPicker_AC554701_CountAndAgentRows(t *testing.T) {
	const id = "background-hold-chat"
	aged := time.Now().Add(-(BackgroundWorkHoldMax + time.Hour))
	for _, fixture := range []string{"claude_status_line_shell_plain.txt", "claude_agent_panel_plain.txt"} {
		pane := statusdetectPaneFixture(t, fixture)
		poller, tracker := newBackgroundHoldPoller(t, pane)
		seedAgedCapture(poller, pane, aged)
		poller.pollOnce(context.Background())
		if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			t.Errorf("%s: %+v, want WORKING", fixture, entry)
		}
	}

	pane, _, _ := strings.Cut(statusdetectPaneFixture(t, "claude_agent_panel_plain.txt"), "  ◯ ")
	poller, tracker := newBackgroundHoldPoller(t, pane)
	seedAgedCapture(poller, pane, aged)
	poller.pollOnce(context.Background())
	if entry := tracker.Get(id); entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		t.Errorf("no row on screen: %+v, want IDLE", entry)
	}
}
