package tmux

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

// PaneState is what one `list-panes` row says about a session's active pane.
type PaneState struct {
	// Dead is tmux's pane_dead: the pane's process exited and `remain-on-exit`
	// is holding the pane (and so the session) present.
	Dead bool
}

// listPanesFormat is the `-F` format ListPaneStates parses. window_active and
// pane_active select, per session, the one pane `display-message -t <session>`
// would have answered for; tabs separate fields because a session name may
// contain spaces but never a tab. The test fake in internal/status emits this
// exact shape, so changing it means changing that too.
const listPanesFormat = "#{session_name}\t#{window_active}\t#{pane_active}\t#{pane_dead}"

// ListPaneStates reports, for every session tmux currently hosts, the state of
// its active pane, in ONE tmux process. The status poller used to spend a
// has-session and a display-message fork per chat per tick to learn the same
// thing.
//
// A session absent from the map does not exist. "No server running" is an
// affirmative empty answer (an idle host has no sessions) and returns an empty
// map with a nil error; any other failure returns an error, so a caller can
// fall back to per-session probes instead of reading an unreadable tmux as a
// fleet of dead sessions. Malformed rows are skipped.
func (c *Client) ListPaneStates(ctx context.Context) (map[string]PaneState, error) {
	cmd := c.cmdFunc(ctx, "tmux", "list-panes", "-a", "-F", listPanesFormat)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = tmuxCommandWaitDelay
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "no server running") {
			return map[string]PaneState{}, nil
		}
		if msg == "" {
			return nil, fmt.Errorf("tmux list-panes: %w", err)
		}
		return nil, fmt.Errorf("tmux list-panes: %w (stderr: %s)", err, msg)
	}
	return parsePaneStates(stdout.String()), nil
}

func parsePaneStates(out string) map[string]PaneState {
	states := make(map[string]PaneState)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) != 4 || fields[0] == "" {
			continue
		}
		if fields[1] != "1" || fields[2] != "1" {
			continue
		}
		states[fields[0]] = PaneState{Dead: fields[3] == "1"}
	}
	return states
}
