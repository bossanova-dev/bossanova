package tmux

import "context"

// keepServerAlias has `tmux kill-server` print a message instead, in the
// machine's default server and while a chat is in it. In a pane $TMUX wins over
// TMUX_TMPDIR, so an agent that means to end a server of its own by
// `TMUX_TMPDIR=… tmux kill-server` ends this one, and every chat with it. Any
// other server ends as asked. tmux looks up an alias by the whole name only, so
// `kill-serve`, which it completes, is the real command.
const keepServerAlias = `kill-server=if-shell -F ` +
	`'#{&&:#{m/r:^(/private)?/tmp/tmux-[0-9]+/default$,#{socket_path}},#{m:*boss-*,#{S:#{session_name} }}}' ` +
	`'display-message -p "Agents of Bossanova run in this tmux server, so it stays. End a server of your own with: tmux -S <its socket> kill-server"' ` +
	`'kill-serve'`

// keepServer sets keepServerAlias, past the aliases tmux and a person's own
// settings have. Best-effort: an older tmux without it goes on as before.
func (c *Client) keepServer(ctx context.Context) {
	_ = c.cmdFunc(ctx, "tmux", "set-option", "-s", "command-alias[90]", keepServerAlias).Run()
}
