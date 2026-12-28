package statusdetect

import (
	"bytes"
	"strings"
	"testing"
)

func TestWaitingOnSubagentRow_ChatPicker_AC281601(t *testing.T) {
	livePane := readCapturedPane(t, "claude_waiting_on_subagent_plain.txt")

	t.Run("live waiting-on-subagent fixture is working with live spinner", func(t *testing.T) {
		if !HasWorkingIndicator(livePane) {
			t.Error("HasWorkingIndicator() = false; live waiting-on-subagent row must report working")
		}
		if _, spinner := NormalizeSpinner(livePane); !spinner {
			t.Error("NormalizeSpinner() spinnerPresent = false; live waiting-on-subagent row must set spinnerPresent")
		}
		if HasLiveBackgroundTasks(livePane) {
			t.Error("HasLiveBackgroundTasks() = true; waiting-on-subagent row is not a background-tasks row")
		}
	})

	t.Run("plural, short, and quoted/backticked task forms match", func(t *testing.T) {
		for _, row := range []string{
			"◯ general-purpose (+2)  waiting on 2 subagents\n",
			"◯ worker  waiting on 3 subagents · verify gates · since 20:33\n",
			"◯ general-purpose (+1)  waiting on 1 subagent · Run `make test` · since 8:33 PM\n",
			"◯ general-purpose (+1)  waiting on 1 subagent · Fix \"stalled-chat\" · since 8:33 PM\n",
		} {
			if !HasWorkingIndicator([]byte(row)) {
				t.Errorf("HasWorkingIndicator(%q) = false, want true", row)
			}
			if _, spinner := NormalizeSpinner([]byte(row)); !spinner {
				t.Errorf("NormalizeSpinner(%q) spinnerPresent = false, want true", row)
			}
		}
	})

	t.Run("completed-turn summary above the row does not retire it", func(t *testing.T) {
		pane := append([]byte("✻ Worked for 4m 12s\n"), livePane...)
		if !HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = false; earlier completed-turn summary must not retire live row")
		}
		if _, spinner := NormalizeSpinner(pane); !spinner {
			t.Error("NormalizeSpinner() spinnerPresent = false; earlier completed-turn summary must not retire live row")
		}
	})

	t.Run("retired by completed-turn summary below the row", func(t *testing.T) {
		pane := append(append([]byte{}, livePane...), []byte("\n✻ Worked for 3m 2s\n")...)
		if HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = true; completed-turn summary below row must retire it")
		}
		if _, spinner := NormalizeSpinner(pane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true; completed-turn summary below row must retire it")
		}
	})

	t.Run("retired by API-error banner below the row", func(t *testing.T) {
		pane := append(append([]byte{}, livePane...), []byte("\n⏺ API Error: Connection lost mid-response. The response above may be incomplete.\n")...)
		if HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = true; API-error banner below row must retire it")
		}
		if _, spinner := NormalizeSpinner(pane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true; API-error banner below row must retire it")
		}
	})

	t.Run("prose, composer drafts, bullets and diffs mentioning waiting on subagents do not match", func(t *testing.T) {
		for _, prose := range []string{
			"⏺ I'm waiting on 1 subagent.\n\n❯ \n",
			"⏺ Still waiting on 2 subagents before continuing.\n\n❯ \n",
			"⏺ Now waiting on 1 subagent\n\n❯ \n",
			"✻ Worked for 1m 2s\n────────────────────────────────────────\n❯ waiting on 1 subagent\n────────────────────────────────────────\n",
			"✻ Worked for 1m 2s\n────────────────────────────────────────\n❯ check why this chat is waiting on 1 subagent\n────────────────────────────────────────\n",
			"  · waiting on 1 subagent\n",
			"  • waiting on 2 subagents\n",
			"+◯ general-purpose (+1)  waiting on 1 subagent\n",
			"  The chat is waiting on 1 subagent\n",
		} {
			if HasWorkingIndicator([]byte(prose)) {
				t.Errorf("HasWorkingIndicator(%q) = true, want false", prose)
			}
			if _, spinner := NormalizeSpinner([]byte(prose)); spinner {
				t.Errorf("NormalizeSpinner(%q) spinnerPresent = true, want false", prose)
			}
		}
	})
}

func TestBackgroundTasksRow_ChatPicker_AC281602(t *testing.T) {
	livePane := readCapturedPane(t, "claude_background_tasks_plain.txt")

	t.Run("live background-tasks fixture is working without spinnerPresent and survives git row", func(t *testing.T) {
		if !bytes.Contains(livePane, []byte("⏺ main")) {
			t.Fatal("fixture must include trailing ⏺ main git row")
		}
		if !HasWorkingIndicator(livePane) {
			t.Error("HasWorkingIndicator() = false; live background-tasks row must report working")
		}
		if !HasLiveBackgroundTasks(livePane) {
			t.Error("HasLiveBackgroundTasks() = false; live background-tasks row must be detected")
		}
		if _, spinner := NormalizeSpinner(livePane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true; background-tasks row must not set spinnerPresent")
		}
	})

	t.Run("singular background task row matches", func(t *testing.T) {
		pane := []byte("⏺ Dispatched a background task.\n────────────────────────────────────────\n❯ \n────────────────────────────────────────\n  · 1 background task · ↓ to manage\n")
		if !HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = false for singular task row")
		}
		if !HasLiveBackgroundTasks(pane) {
			t.Error("HasLiveBackgroundTasks() = false for singular task row")
		}
		if _, spinner := NormalizeSpinner(pane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true for singular task row")
		}
	})

	t.Run("retired by completed-turn summary below the row", func(t *testing.T) {
		pane := append(append([]byte{}, livePane...), []byte("\n✻ Worked for 3m 2s\n")...)
		if HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = true; completed-turn summary below row must retire it")
		}
		if HasLiveBackgroundTasks(pane) {
			t.Error("HasLiveBackgroundTasks() = true; completed-turn summary below row must retire it")
		}
	})

	t.Run("retired by API-error banner below the row", func(t *testing.T) {
		pane := append(append([]byte{}, livePane...), []byte("\n⏺ API Error: Connection lost mid-response. The response above may be incomplete.\n")...)
		if HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = true; API-error banner below row must retire it")
		}
		if HasLiveBackgroundTasks(pane) {
			t.Error("HasLiveBackgroundTasks() = true; API-error banner below row must retire it")
		}
	})

	t.Run("frozen backgrounded-agent transcript row and agent statusline alone do not match", func(t *testing.T) {
		pane := []byte("" +
			"⏺ Finished the turn.\n" +
			"  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)\n" +
			"\n" +
			"✻ Sautéed for 4m 54s · done 6:21 PM\n" +
			"────────────────────────────────────────\n" +
			"❯ \n" +
			"────────────────────────────────────────\n" +
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← 1 agent\n")
		if HasLiveBackgroundTasks(pane) {
			t.Error("HasLiveBackgroundTasks() = true; frozen transcript row and statusline must not match")
		}
		if HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = true; frozen transcript row and statusline must not match")
		}
		if _, spinner := NormalizeSpinner(pane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true; frozen transcript row must not set spinnerPresent")
		}
	})

	t.Run("BOS-2165 finished-turn background-shell fixture retains its contract", func(t *testing.T) {
		pane := readCapturedPane(t, "claude_turn_done_background_shell_plain.txt")
		if _, spinner := NormalizeSpinner(pane); spinner {
			t.Error("NormalizeSpinner() spinnerPresent = true; BOS-2165 fixture must keep spinnerPresent false")
		}
		if !HasWorkingIndicator(pane) {
			t.Error("HasWorkingIndicator() = false; BOS-2165 fixture must keep HasWorkingIndicator true")
		}
		if HasLiveBackgroundTasks(pane) {
			t.Error("HasLiveBackgroundTasks() = true; BOS-2165 fixture has no live background-tasks row")
		}
	})

	t.Run("standalone row variants with optional indent, bullet and trailing padding match", func(t *testing.T) {
		for _, row := range []string{
			"· 1 background task · ↓ to manage\n",
			"  2 background tasks · ↓ to manage   \n",
			"  • 3 background tasks · ↓ to manage\n",
		} {
			if !HasWorkingIndicator([]byte(row)) {
				t.Errorf("HasWorkingIndicator(%q) = false, want true", row)
			}
			if !HasLiveBackgroundTasks([]byte(row)) {
				t.Errorf("HasLiveBackgroundTasks(%q) = false, want true", row)
			}
			if _, spinner := NormalizeSpinner([]byte(row)); spinner {
				t.Errorf("NormalizeSpinner(%q) spinnerPresent = true, want false", row)
			}
		}
	})

	t.Run("inline Claude Code statusline rows with mode, PR, agent, or effort segments match", func(t *testing.T) {
		for _, row := range []string{
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · 2 background tasks · ↓ to manage\n",
			"  ⏵⏵ bypass permissions on · PR #2225 · 2 background tasks · ↓ to manage · ← 1 agent\n",
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · PR #2068 · 2 background tasks · ↓ to manage · ← 1 agent            ◐ medium · /effort\n",
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · 2 background tasks · ↓ to manage                                   ◐ medium · /effort\n",
			"  ⏵⏵ bypass permissions on (shift+tab to cycle) · 2 background tasks · ↓ to manage ◐ medium · /effort\n",
			"  ⏸ plan mode on (shift+tab to cycle) · 1 background task · ↓ to manage\n",
			"  ⏵ accept edits on (shift+tab to cycle) · 2 background tasks · ↓ to manage\n",
			"  ? for shortcuts · 2 background tasks · ↓ to manage\n",
			"  PR #2068 · 2 background tasks · ↓ to manage · ← 1 agent\n",
			"  · 2 background tasks · ↓ to manage · ← 1 agent\n",
			"  · 2 background tasks · ↓ to manage                                                                                 ◐ medium · /effort\n",
		} {
			pane := "⏺ Dispatched background work.\n\n✻ Sautéed for 4m 54s · done 6:21 PM\n────────────────────────────────────────\n❯ \n────────────────────────────────────────\n" + row + "  ⏺ main\n"
			if !HasWorkingIndicator([]byte(pane)) {
				t.Errorf("HasWorkingIndicator(%q) = false, want true", row)
			}
			if !HasLiveBackgroundTasks([]byte(pane)) {
				t.Errorf("HasLiveBackgroundTasks(%q) = false, want true", row)
			}
			if _, spinner := NormalizeSpinner([]byte(pane)); spinner {
				t.Errorf("NormalizeSpinner(%q) spinnerPresent = true, want false", row)
			}

			retired := pane + "\n✻ Worked for 3m 2s\n"
			if HasLiveBackgroundTasks([]byte(retired)) {
				t.Errorf("HasLiveBackgroundTasks(retired %q) = true, want false", row)
			}
		}
	})

	t.Run("composer prompt, transcript prose and diff lines quoting the phrase do not match", func(t *testing.T) {
		for _, sample := range []string{
			"✻ Worked for 1m 2s\n────────────────────────────────────────\n❯ Explain \"2 background tasks · ↓ to manage\"\n────────────────────────────────────────\n",
			"❯ ⏵⏵ bypass permissions on · 2 background tasks · ↓ to manage\n",
			"⏺ The CLI prints \"· 2 background tasks · ↓ to manage\" while running.\n\n❯ \n",
			"⏺ ⏵⏵ bypass permissions on · 2 background tasks · ↓ to manage\n\n❯ \n",
			"  The statusline shows · 2 background tasks · ↓ to manage\n",
			"  ⏵⏵ bypass permissions on · \"2 background tasks · ↓ to manage\"\n",
			"+  · 2 background tasks · ↓ to manage\n",
			"+  ⏵⏵ bypass permissions on · 2 background tasks · ↓ to manage\n",
			"  · 2 background tasks · ↓ to manage (example)\n",
		} {
			if HasLiveBackgroundTasks([]byte(sample)) {
				t.Errorf("HasLiveBackgroundTasks(%q) = true, want false", sample)
			}
			if HasWorkingIndicator([]byte(sample)) {
				t.Errorf("HasWorkingIndicator(%q) = true, want false", sample)
			}
		}
	})

	t.Run("empty pane returns false", func(t *testing.T) {
		if HasLiveBackgroundTasks(nil) {
			t.Error("HasLiveBackgroundTasks(nil) = true, want false")
		}
	})
}

func TestPermissionMenusWithBackgroundTasks_ChatPicker_AC281603(t *testing.T) {
	numberedPane := readCapturedPane(t, "claude_permission_menu_background_tasks_plain.txt")
	boxedPane := readCapturedPane(t, "claude_approval_menu_background_tasks_plain.txt")

	t.Run("numbered permission menu with background-tasks row is question and modal", func(t *testing.T) {
		if !HasQuestionPrompt(numberedPane) {
			t.Error("HasQuestionPrompt() = false; numbered permission menu above background-tasks row must read as question")
		}
		if !HasModalPrompt(numberedPane) {
			t.Error("HasModalPrompt() = false; numbered permission menu above background-tasks row must read as modal")
		}
	})

	t.Run("boxed approval menu with background-tasks row is question and modal", func(t *testing.T) {
		if selectorRe.Match(StripANSI(boxedPane)) {
			t.Fatal("boxed fixture lost its border chrome; Pattern 1 would match instead of Pattern 2b")
		}
		if !HasQuestionPrompt(boxedPane) {
			t.Error("HasQuestionPrompt() = false; boxed approval menu above background-tasks row must read as question")
		}
		if !HasModalPrompt(boxedPane) {
			t.Error("HasModalPrompt() = false; boxed approval menu above background-tasks row must read as modal")
		}
	})

	t.Run("boxed approval menu with waiting-on-subagent row below footer is question and modal", func(t *testing.T) {
		pane := bytes.Replace(
			boxedPane,
			[]byte("· 2 background tasks · ↓ to manage"),
			[]byte("◯ general-purpose (+1)  waiting on 1 subagent · run build · since 8:33 PM"),
			1,
		)
		if !HasQuestionPrompt(pane) {
			t.Error("HasQuestionPrompt() = false; boxed approval menu above waiting-on-subagent row must read as question")
		}
		if !HasModalPrompt(pane) {
			t.Error("HasModalPrompt() = false; boxed approval menu above waiting-on-subagent row must read as modal")
		}
	})

	t.Run("menus with inline statusline background-tasks row below are question and modal", func(t *testing.T) {
		inlineRow := []byte("⏵⏵ bypass permissions on (shift+tab to cycle) · PR #2068 · 2 background tasks · ↓ to manage · ← 1 agent      ◐ medium · /effort")
		for _, tc := range []struct {
			name string
			base []byte
		}{
			{"numbered permission menu", numberedPane},
			{"boxed approval menu", boxedPane},
		} {
			pane := bytes.Replace(tc.base, []byte("· 2 background tasks · ↓ to manage"), inlineRow, 1)
			if bytes.Equal(pane, tc.base) {
				t.Fatalf("%s: replacement did not change fixture", tc.name)
			}
			if !HasQuestionPrompt(pane) {
				t.Errorf("%s: HasQuestionPrompt() = false, want true", tc.name)
			}
			if !HasModalPrompt(pane) {
				t.Errorf("%s: HasModalPrompt() = false, want true", tc.name)
			}
		}
	})

	t.Run("live spinner row under numbered options still breaks Pattern 1", func(t *testing.T) {
		pane := bytes.Replace(
			numberedPane,
			[]byte("· 2 background tasks · ↓ to manage"),
			[]byte("· Thinking… (12s)"),
			1,
		)
		if bytes.Equal(pane, numberedPane) {
			t.Fatal("replacement did not change fixture")
		}
		if HasQuestionPrompt(pane) {
			t.Error("HasQuestionPrompt() = true; live spinner row under options must still break Pattern 1")
		}
		if HasModalPrompt(pane) {
			t.Error("HasModalPrompt() = true; live spinner row under options must still break Pattern 1")
		}
	})

	t.Run("answered boxed approval menu with Claude response mentioning waiting on subagent stays non-modal", func(t *testing.T) {
		pane := bytes.Replace(
			boxedPane,
			[]byte("· 2 background tasks · ↓ to manage"),
			[]byte("⏺ Now waiting on 1 subagent"),
			1,
		)
		if HasModalPrompt(pane) {
			t.Error("HasModalPrompt() = true; Claude response row below approval footer must keep menu non-modal")
		}
		if HasQuestionPrompt(pane) {
			t.Error("HasQuestionPrompt() = true; Claude response row below approval footer must not read as question")
		}
	})

	t.Run("answered boxed approval menu with real output below background-tasks row stays non-modal", func(t *testing.T) {
		pane := append(append([]byte{}, boxedPane...), []byte(strings.Repeat("     Removed 412 files from the build directory\n", 4))...)
		if HasModalPrompt(pane) {
			t.Error("HasModalPrompt() = true; real output below approval footer must keep menu non-modal")
		}
		if HasQuestionPrompt(pane) {
			t.Error("HasQuestionPrompt() = true; real output below approval footer must not read as question")
		}
	})
}

func TestBackgroundCountAndAgentRows_ChatPicker_AC554701(t *testing.T) {
	shellPane := string(readCapturedPane(t, "claude_status_line_shell_plain.txt"))
	agentPane := string(readCapturedPane(t, "claude_agent_panel_plain.txt"))
	const agentRow = "  ◯ pstack:poteto-agent  Waiting on lint and test gates                       46m 34s · ↓\n"
	const shellRow = "  ⏵⏵ bypass permissions on · PR #5033 · 1 shell · ↓ to manage\n"

	live := map[string]string{"shell on the status line": shellPane, "agent in the panel": agentPane}
	for _, row := range []string{
		"  ⏵⏵ bypass permissions on · 5 shells · ↓ to manage\n",
		"  ⏵⏵ bypass permissions on · 1 shell · /tasks to see subagents · ↓ to manage\n",
		"  ⏵⏵ bypass permissions on · 2 monitors · ↓ to manage\n",
		"  ? for shortcuts · 3 agents · ↓ to manage\n",
	} {
		live[row] = strings.Replace(shellPane, shellRow, row, 1)
	}
	for _, row := range []string{
		"  ◯ general-purpose  Reading the docs                59s · ↓ 91.4k tokens\n",
		"  ◯ general-purpose  Checking the build         1h 2m 3s · ↓ 1.2m tokens\n",
		"  ◯ reviewer  waiting on 1 shell · Review the PR · since 11:09 AM\n",
	} {
		live[row] = strings.Replace(agentPane, agentRow, row, 1)
	}
	for name, pane := range live {
		if !HasLiveBackgroundTasks([]byte(pane)) || !HasWorkingIndicator([]byte(pane)) {
			t.Errorf("%s: not read as live background work", name)
		}
	}

	idle := strings.Replace(agentPane, agentRow, "", 1)
	for name, pane := range map[string]string{
		"no row, and a bare ↓ to manage": idle,
		"rows quoted in the transcript":  shellRow + agentRow + idle,
		"rows quoted in a draft":         strings.Replace(idle, "❯ \n", "❯ why does it show\n"+shellRow+agentRow, 1),
	} {
		if HasLiveBackgroundTasks([]byte(pane)) || HasWorkingIndicator([]byte(pane)) {
			t.Errorf("%s: read as live background work", name)
		}
	}
}
