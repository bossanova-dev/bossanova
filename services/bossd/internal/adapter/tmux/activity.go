package tmux

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SessionActivity is when a live tmux session last did something, from the tmux
// server's own clocks, so it survives a daemon restart.
type SessionActivity struct {
	Name            string
	Created         time.Time
	AttachedClients int
	// LastInput is tmux's session_activity. A client attaching or typing
	// advances it; pane output, send-keys and paste-buffer do not. So input a
	// person typed reads later than both Created and LastAttached, and input
	// boss itself delivered never moves it.
	LastInput time.Time
	// LastAttached is when a client last attached, or zero when none ever has.
	LastAttached time.Time
	// LastOutput is tmux's window_activity: when the pane last changed.
	LastOutput time.Time
}

// attachSettle is how long after a client attaches, or a session is created,
// input is still put down to the terminal itself (its replies to tmux's
// capability queries) rather than to a person.
const attachSettle = 3 * time.Second

// TypedAt is when a person last typed into the session, or zero when nothing
// shows one ever did.
func (a SessionActivity) TypedAt() time.Time {
	if a.LastInput.Sub(a.Created) <= attachSettle {
		return time.Time{}
	}
	if !a.LastAttached.IsZero() && a.LastInput.Sub(a.LastAttached) <= attachSettle {
		return time.Time{}
	}
	return a.LastInput
}

const listActivityFormat = "#{session_name}\t#{session_created}\t#{session_attached}\t#{session_activity}\t#{session_last_attached}\t#{window_activity}"

// ListSessionActivity returns every live tmux session with its activity clocks.
// Its error contract is ListSessions's: no server is an empty list, and any
// other failure is an error.
func (c *Client) ListSessionActivity(ctx context.Context) ([]SessionActivity, error) {
	cmd := c.cmdFunc(ctx, "tmux", "list-sessions", "-F", listActivityFormat)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = tmuxCommandWaitDelay
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "no server running") {
			return nil, nil
		}
		return nil, fmt.Errorf("tmux list-sessions: %w (stderr: %s)", err, msg)
	}
	var out []SessionActivity
	for _, line := range strings.Split(stdout.String(), "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) != 6 || fields[0] == "" {
			continue
		}
		attached, err := strconv.Atoi(strings.TrimSpace(fields[2]))
		if err != nil {
			continue
		}
		out = append(out, SessionActivity{
			Name:            fields[0],
			Created:         unixField(fields[1]),
			AttachedClients: attached,
			LastInput:       unixField(fields[3]),
			LastAttached:    unixField(fields[4]),
			LastOutput:      unixField(fields[5]),
		})
	}
	return out, nil
}

// unixField parses a tmux epoch-seconds field; empty or malformed is zero.
func unixField(field string) time.Time {
	secs, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
	if err != nil || secs <= 0 {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}
