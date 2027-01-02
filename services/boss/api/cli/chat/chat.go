package chat

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/recurser/boss/internal/domain/rpc"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/display"

	"github.com/google/uuid"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/recurser/bossalib/contract/daemon/chatdelivery"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Client is the transport surface used by the chat commands.
type Client interface {
	cliutil.SessionLister
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
	SendChatMessage(context.Context, *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error)
	UpdateChatTitle(context.Context, string, string) error
	RecordChat(context.Context, *pb.RecordChatRequest) (*pb.AgentChat, error)
	GetChatTranscript(context.Context, *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
	GetChatStatuses(context.Context, string) ([]*pb.ChatStatusEntry, error)
	DeleteChat(context.Context, string, pb.DeleteChatRequest_DeletionReason) error
	ListTrashedChats(context.Context, string) ([]*pb.AgentChat, error)
	RestoreChat(context.Context, string, string) (*pb.AgentChat, error)
}

type group struct{ newClient cliutil.ClientFactory[Client] }

// New constructs the chat command group with its client factory.
func New(factory cliutil.ClientFactory[Client]) *cobra.Command {
	return (&group{newClient: factory}).chatCmd()
}

func (g *group) chatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Interact with session chats headlessly",
	}

	// send subcommand
	send := &cobra.Command{
		Use:   "send <session-id|chat-id> <message>",
		Short: "Send a message to a chat",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runChatSend(cmd, args[0], args[1])
		},
	}
	// Default true: `boss chat send` is a human/script sending a message and
	// expecting the agent to act on it, so the message is submitted (Enter +
	// verified) — single- and multi-line payloads alike since BOS-488.
	// --submit=false is the deliberate opt-out that only stages the message in
	// the composer, leaving the target idle until someone presses Enter.
	//
	// This is the same contract the MCP send_chat_message tool states for an
	// omitted submit (BOS-1270). The two surfaces are kept aligned on purpose:
	// a caller that learns the rule on one must not be surprised by the other.
	send.Flags().Bool("submit", true, "Submit the message (press Enter and verify); false prefills the composer without submitting")
	// Default true: this is what `boss chat send` has always done, and it matches
	// the MCP send_chat_message default. The flag exists so a caller can opt OUT
	// (--wake-if-asleep=false) — e.g. to leave a deliberately stopped chat
	// stopped — not to change the default for everyone else.
	send.Flags().Bool("wake-if-asleep", true, "Wake a sleeping chat before delivering; false leaves a stopped chat stopped")
	send.Flags().Bool(cliutil.JSONFlagName, false, "Emit the delivery outcome as a machine-readable JSON envelope")

	// new subcommand
	newChat := &cobra.Command{
		Use:   "new <session-id>",
		Short: "Start a new live chat inside an existing session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runChatNew(cmd, args[0])
		},
	}
	newChat.Flags().String("title", "", "Title for the new chat")
	newChat.Flags().String("role", "operator", "Purpose of the new chat: operator, coordinator, build, repair or verify. Automation may replace an idle build, repair or verify chat, never an operator or coordinator one")
	newChat.Flags().String("agent", "", "Agent plugin to run (empty inherits the session's agent)")
	newChat.Flags().String("model", "", "Agent model id (empty inherits the session's model when the chat runs the session's agent, else the agent's default; a Claude verify or repair chat never inherits it and runs the pinned plugin model, else sonnet)")
	newChat.Flags().String("effort", "", "Agent reasoning effort, such as low or high (empty inherits like --model)")
	newChat.Flags().String("pool", "",
		"Run this chat's main agent on the best usable key of this pool (a third-party pool name, or anthropic). Claude only")
	newChat.Flags().String("subagent-pool", "",
		"Run this chat's no-model subagents on this pool (a third-party pool name, or anthropic). Claude only; "+
			"must differ from the main pool. --subagent-pool= (empty) keeps subagents on the main pool even when the session sets one")
	newChat.Flags().Bool(cliutil.JSONFlagName, false, "Emit the new chat as a machine-readable JSON envelope")

	// show subcommand
	show := &cobra.Command{
		Use:   "show <session-id|chat-id>",
		Short: "Print a chat transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runChatShow(cmd, args[0])
		},
	}
	show.Flags().Int32("limit", 0, "Maximum number of messages to show (0 = all)")
	show.Flags().Bool("result-only", false, "Print only the final assistant result text")

	// wait subcommand
	wait := &cobra.Command{
		Use:   "wait <session-id|chat-id>",
		Short: "Wait for a chat to become idle, then print the result",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runChatWait(cmd, args[0])
		},
	}
	wait.Flags().Duration("timeout", 30*time.Minute, "Maximum time to wait (e.g. 5m, 1h)")
	wait.Flags().Bool(cliutil.JSONFlagName, false,
		"Emit the outcome as a stable JSON schema, including the chat's liveness "+
			"discriminators on a timeout, instead of the plain result text")

	// rename subcommand. MinimumNArgs(2) plus the strings.Join mirrors
	// `boss rename` (main.go renameCmd) so a multi-word title can be typed
	// without quoting, exactly as it can for a session.
	rename := &cobra.Command{
		// A cobra usage grammar, not a sentence: ellipsis: literal-dots ok
		Use:   "rename <session-id|chat-id> <new-title...>",
		Short: "Rename a chat (updates its title)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, title := chatRenameArgs(args)
			return g.runChatRename(cmd, target, title)
		},
	}

	cmd.AddCommand(newChat, send, show, wait, rename, g.chatDeleteCmd(), g.chatTrashCmd())
	return cmd
}

func (g *group) runChatSend(cmd *cobra.Command, chatID, message string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return chatSend(context.Background(), c, cmd, chatID, message)
}

// chatSendClient is the client surface `boss chat send` needs. Narrowing it here
// (rather than taking client) is what lets a test drive the real send
// path — flag parsing included — and read back the request that reached the
// daemon, which is the only place the wake/submit flags are observable.
type chatSendClient interface {
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
	SendChatMessage(context.Context, *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error)
}

func chatSend(ctx context.Context, c chatSendClient, cmd *cobra.Command, chatID, message string) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	target, err := resolveChatTarget(ctx, c, chatID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}

	submit, _ := cmd.Flags().GetBool("submit")
	// GetBool returns the registered default (true) when the flag is absent, so
	// an existing caller that never passes it keeps today's wake-then-deliver
	// behaviour.
	wake, _ := cmd.Flags().GetBool("wake-if-asleep")
	requester := os.Getenv("BOSS_AGENT_SESSION_ID")
	resp, err := c.SendChatMessage(ctx, &pb.SendChatMessageRequest{
		// Names the agent chat this runs in, so its message is not taken for a
		// person's reply. A script can outlive that chat's environment, and then
		// says at least that no person wrote this.
		RequesterAgentSessionId: requester,
		IsScript:                requester == "" && (isAgentCommand() || !term.IsTerminal(int(os.Stdin.Fd()))), // #nosec G115 -- a file descriptor fits an int
		AgentSessionId:          target.AgentSessionID,
		Message:                 message,
		WakeIfAsleep:            wake,
		Submit:                  submit,
	})
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("send message: %w", err))
	}

	if asJSON {
		return cliutil.EmitJSON(cmd, chatSendJSON{
			AgentSessionID:  target.AgentSessionID,
			TmuxSessionName: resp.GetTmuxSessionName(),
			Delivery:        newChatDeliveryJSON(resp),
		})
	}
	reportChatSendOutcome(cmd.OutOrStdout(), resp)
	return nil
}

// isAgentCommand reports whether an agent that Bossanova did not start runs
// this. agy and Codex give their commands a terminal, so a terminal alone does
// not mean a person.
func isAgentCommand() bool {
	return slices.ContainsFunc([]string{"ANTIGRAVITY_AGENT", "CLAUDECODE", "CODEX_THREAD_ID"}, func(name string) bool {
		return os.Getenv(name) != ""
	})
}

// chatSendJSON is the `boss chat send --json` envelope. The exit status is 0
// for every delivery state, as on the human path, so a driver reads
// delivery.delivery_state: only SUBMITTED and QUEUED mean the agent has the
// message.
type chatSendJSON struct {
	AgentSessionID  string           `json:"agent_session_id"`
	TmuxSessionName string           `json:"tmux_session_name,omitempty"`
	Delivery        chatDeliveryJSON `json:"delivery"`
}

// chatDeliveryJSON is a SendChatMessageResponse's outcome, shared by every
// `--json` command that sends into a chat. delivery_state is the proto enum
// name (DELIVERY_STATE_SUBMITTED, _QUEUED, _UNCONFIRMED, _UNSPECIFIED).
type chatDeliveryJSON struct {
	Delivered     bool   `json:"delivered"`
	DeliveryState string `json:"delivery_state"`
	Notice        string `json:"notice,omitempty"`
}

func newChatDeliveryJSON(resp *pb.SendChatMessageResponse) chatDeliveryJSON {
	return chatDeliveryJSON{
		Delivered:     resp.GetDelivered(),
		DeliveryState: resp.GetDeliveryState().String(),
		Notice:        resp.GetNoticeText(),
	}
}

// chatRenameArgs splits `rename <target> <title...>` into the target and a
// single-spaced title, the same way renameCmd does for `boss rename`. It is a
// named function rather than an inline join so the multi-word wiring is
// assertable on its own: everything downstream of it needs a live client, so a
// test that went through RunE could never observe the joined title.
func chatRenameArgs(args []string) (target, title string) {
	return args[0], strings.Join(args[1:], " ")
}

func (g *group) runChatRename(cmd *cobra.Command, target, title string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return chatRename(context.Background(), c, cmd.OutOrStdout(), target, title)
}

// chatRenameClient is the client surface `boss chat rename` needs. It is
// narrowed for the same reason chatSendClient is: a test can then drive the real
// rename path and read back the (chat id, title) pair that reached the daemon,
// which is the only place the resolution and the joined title are observable —
// UpdateChatTitleResponse is an empty message.
type chatRenameClient interface {
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
	UpdateChatTitle(ctx context.Context, agentSessionID, title string) error
}

// chatRename renames the chat named by a session id or a chat id. The empty
// check runs BEFORE resolution so `boss chat rename <id> "   "` costs no RPC:
// cobra's MinimumNArgs(2) counts arguments, not content, so a whitespace-only
// title reaches here as a satisfied arg list.
func chatRename(ctx context.Context, c chatRenameClient, w io.Writer, target, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("rename: new title must not be empty")
	}

	resolved, err := resolveChatTarget(ctx, c, target)
	if err != nil {
		return err
	}

	if err := c.UpdateChatTitle(ctx, resolved.AgentSessionID, title); err != nil {
		return fmt.Errorf("rename chat: %w", err)
	}

	// UpdateChatTitleResponse is an empty message, so — unlike `boss rename`,
	// which echoes the server's own Title back — there is nothing to echo. Print
	// the id we resolved and the title we sent.
	_, _ = fmt.Fprintf(w, "Chat %s renamed to %q.\n", resolved.AgentSessionID, title)
	return nil
}

// runChatNew starts a brand-new live chat inside an existing session. It is the
// CLI counterpart of the MCP `start_chat` tool and composes over the same
// RecordChat(resume=false) primitive: mint the agent_session_id here (matching
// the daemon, web and MCP), then let the daemon spawn a live agent in the
// session's existing worktree and branch.
func (g *group) runChatNew(cmd *cobra.Command, sessionID string) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)

	c, err := g.newClient(cmd)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	ctx := context.Background()
	sessionID, err = cliutil.ResolveSessionID(c, ctx, sessionID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}

	title, _ := cmd.Flags().GetString("title")
	roleName, _ := cmd.Flags().GetString("role")
	role, err := parseChatRole(roleName)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	// An empty --agent, --model or --effort is left unset on purpose: the daemon
	// then inherits the session's own value. Defaulting it CLI-side would pin a
	// chat to whatever the CLI guessed rather than what the session runs.
	unsetIfEmpty := func(flag string) *string {
		if v, _ := cmd.Flags().GetString(flag); v != "" {
			return &v
		}
		return nil
	}

	// --pool and --subagent-pool carry flag PRESENCE: an absent --subagent-pool
	// leaves the chat on its session's subagent pool, an explicit empty one
	// pins it to the main pool.
	var pool, subagentPool *string
	if cmd.Flags().Changed("pool") {
		v, _ := cmd.Flags().GetString("pool")
		if v == "" {
			return cliutil.EmitJSONFailure(cmd, asJSON, cliutil.CodedError(cliutil.CodeInvalidArgument, fmt.Errorf("--pool needs a pool name (or anthropic)")))
		}
		pool = &v
	}
	if cmd.Flags().Changed("subagent-pool") {
		v, _ := cmd.Flags().GetString("subagent-pool")
		subagentPool = &v
	}

	// The caller does not get to supply the id — registering a pre-existing
	// agent_session_id is `record_chat`'s job, not this command's.
	id := uuid.NewString()
	chat, err := c.RecordChat(ctx, &pb.RecordChatRequest{
		SessionId:      sessionID,
		AgentSessionId: id,
		Title:          title,
		AgentName:      unsetIfEmpty("agent"),
		Role:           role,
		Model:          unsetIfEmpty("model"),
		Effort:         unsetIfEmpty("effort"),
		Pool:           pool,
		SubagentPool:   subagentPool,
	})
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("start chat: %w", err))
	}

	// RecordChat succeeds even when no tmux session was created — the row is
	// persisted with nothing listening behind it. Reporting success here would
	// hand back an agent_session_id a `chat send` can never reach, so refuse it
	// the same way MCP's start_chat does.
	if chat.GetTmuxSessionName() == "" {
		return cliutil.EmitJSONFailure(cmd, asJSON, cliutil.CodedError(cliutil.CodeAgentNotSpawned,
			fmt.Errorf("could not spawn a live agent: no tmux session was created for chat %s (is tmux available on the daemon host?)", id)))
	}

	if asJSON {
		return cliutil.EmitJSON(cmd, newChatJSON(chat))
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "session-id: %s\nchat-id:    %s\n",
		chat.GetSessionId(), chat.GetAgentSessionId())
	return nil
}

// parseChatRole maps a --role spelling onto the wire enum. An unknown spelling
// is refused rather than recorded as a legacy chat, because a typo there would
// silently make a verify chat invisible to the stage that looks for it.
func parseChatRole(name string) (pb.ChatRole, error) {
	role, ok := pb.ChatRole_value["CHAT_ROLE_"+strings.ToUpper(strings.TrimSpace(name))]
	if !ok || pb.ChatRole(role) == pb.ChatRole_CHAT_ROLE_UNSPECIFIED {
		return pb.ChatRole_CHAT_ROLE_UNSPECIFIED, fmt.Errorf("unknown --role %q: want operator, coordinator, build, repair or verify", name)
	}
	return pb.ChatRole(role), nil
}

// chatNewJSON is the `boss chat new --json` success envelope. It is nested under
// a `chat` key so the envelope can gain siblings later without a caller having
// to re-root its parsing.
type chatNewJSON struct {
	Chat chatNewChatJSON `json:"chat"`
}

type chatNewChatJSON struct {
	AgentSessionID string `json:"agent_session_id"`
	SessionID      string `json:"session_id"`
	Title          string `json:"title"`
	Role           string `json:"role"`
	// TmuxSessionName is the live pane behind the chat. It is always non-empty
	// on a success envelope — an empty one is rejected as AGENT_NOT_SPAWNED
	// before we get here — but it is emitted so a driver can name the pane.
	TmuxSessionName string `json:"tmux_session_name"`
}

func newChatJSON(chat *pb.AgentChat) chatNewJSON {
	return chatNewJSON{Chat: chatNewChatJSON{
		AgentSessionID:  chat.GetAgentSessionId(),
		SessionID:       chat.GetSessionId(),
		Title:           chat.GetTitle(),
		Role:            display.ChatRoleName(chat.GetRole()),
		TmuxSessionName: chat.GetTmuxSessionName(),
	}}
}

// reportChatSendOutcome renders a SendChatMessageResponse for a human. It is
// split out of runChatSend so the three-way outcome can be asserted without
// standing up a daemon client.
func reportChatSendOutcome(w io.Writer, resp *pb.SendChatMessageResponse) {
	// notice_text is the ONE field every converter forwards, so bossd appends the
	// resend guidance to it rather than leaving it to delivery_state readers.
	// Lift it back out here so it can be printed once, on its own line, instead
	// of trailing ~300 characters behind the detail it applies to.
	detail, guidance := chatdelivery.SplitGuidance(resp.GetNoticeText())

	// A queued delivery is a success with a caveat, not a failure: the agent was
	// mid-turn, so it took the message into its own queue and will run it when
	// the current turn ends (BOS-599). It is separated from the unconfirmed
	// branch below because the two call for OPPOSITE actions — resend vs do not
	// resend — and rendering one as the other is how a user ends up running the
	// message twice. Like that branch it keys on the guidance as well as the
	// state, so a response from an older bosso that omitted delivery_state still
	// renders as queued rather than falling through to the generic notice.
	if resp.GetDeliveryState() == pb.SendChatMessageResponse_DELIVERY_STATE_QUEUED ||
		guidance == chatdelivery.QueuedGuidance {
		headline := "delivery queued" + chatSendPaneSuffix(detail, resp.GetTmuxSessionName())
		if detail != "" {
			headline += ": " + detail
		}
		_, _ = fmt.Fprintln(w, headline)
		if guidance == "" {
			guidance = chatdelivery.QueuedGuidance
		}
		_, _ = fmt.Fprintln(w, guidance)
		return
	}

	// An unconfirmed submit is neither "delivered" nor a clean failure: the
	// verifier could not read the pane, so the message may or may not have been
	// submitted (BOS-598). Label it explicitly and make sure the tmux session is
	// named, so the user can go look at the pane the guidance tells them to
	// check. Exit status is deliberately unchanged (0), matching the pre-existing
	// "not delivered" path: the send did not fail, its outcome is unknown, and a
	// non-zero exit is exactly what would prompt a script to blindly retry.
	//
	// The guidance in notice_text is the second, converter-proof tell: a response
	// from an older bosso can still reach us with delivery_state UNSPECIFIED, so
	// keying on the state alone rendered a cloud operator's unconfirmed submit
	// through the generic notice branch below — which never names the pane. A
	// "/boss switch" notice carries no guidance, so that path still falls through
	// unchanged.
	if resp.GetDeliveryState() == pb.SendChatMessageResponse_DELIVERY_STATE_UNCONFIRMED || guidance != "" {
		headline := "delivery unconfirmed" + chatSendPaneSuffix(detail, resp.GetTmuxSessionName())
		if detail != "" {
			headline += ": " + detail
		}
		_, _ = fmt.Fprintln(w, headline)
		if guidance == "" {
			guidance = chatdelivery.ResendGuidance
		}
		_, _ = fmt.Fprintln(w, guidance)
		return
	}

	// A non-empty notice means bossd handled the message mechanically instead of
	// delivering it — today, a "/boss switch" account switch intercepted before
	// the pane (Delivered is false on that path). Surface the outcome verbatim so
	// the CLI user sees "switched to <label>" rather than a bare "not delivered".
	if detail != "" {
		_, _ = fmt.Fprintln(w, detail)
		return
	}

	if resp.GetDelivered() {
		_, _ = fmt.Fprintf(w, "delivered (tmux: %s)\n", resp.GetTmuxSessionName())
		return
	}
	_, _ = fmt.Fprintln(w, "not delivered")
}

// chatSendPaneSuffix names the tmux session when the detail does not already.
// bossd builds an unconfirmed notice from a verifier error that names the pane
// inline, so appending it unconditionally printed the same session twice; but a
// response reaching the CLI over the proxy can carry a detail that never names
// it, and tmux_session_name is forwarded by every converter.
func chatSendPaneSuffix(detail, sessionName string) string {
	if sessionName == "" || strings.Contains(detail, sessionName) {
		return ""
	}
	return fmt.Sprintf(" (tmux: %s)", sessionName)
}

type chatTarget struct {
	SessionID      string
	AgentSessionID string
}

func resolveChatTarget(ctx context.Context, c interface {
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
}, target string) (chatTarget, error) {
	sess, err := c.GetSession(ctx, target, rpc.SessionReadOptions{})
	if err == nil && sess != nil {
		if agentSessionID := sess.GetAgentSessionId(); agentSessionID != "" {
			return chatTarget{SessionID: sess.GetId(), AgentSessionID: agentSessionID}, nil
		}
		return chatTarget{}, fmt.Errorf("session %s has no primary chat id", target)
	}
	if err == nil {
		return chatTarget{AgentSessionID: target}, nil
	}
	if rpcerr.KindOf(err) == rpcerr.NotFound {
		return chatTarget{AgentSessionID: target}, nil
	}
	return chatTarget{}, fmt.Errorf("resolve chat target: %w", err)
}

func (g *group) runChatShow(cmd *cobra.Command, chatID string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}

	limit, _ := cmd.Flags().GetInt32("limit")
	resultOnly, _ := cmd.Flags().GetBool("result-only")

	ctx := context.Background()
	target, err := resolveChatTarget(ctx, c, chatID)
	if err != nil {
		return err
	}

	resp, err := c.GetChatTranscript(ctx, &pb.GetChatTranscriptRequest{
		SessionId:      target.SessionID,
		AgentSessionId: target.AgentSessionID,
		MaxMessages:    limit,
	})
	if err != nil {
		return fmt.Errorf("get transcript: %w", err)
	}
	if !resp.Exists {
		if reason := resp.GetReason(); reason != "" {
			return fmt.Errorf("chat %s not found: %s", chatID, reason)
		}
		return fmt.Errorf("chat %s not found", chatID)
	}

	if resultOnly {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), resp.FinalAssistantText)
		return nil
	}

	for _, msg := range resp.Messages {
		role := strings.ToUpper(msg.Role)
		ts := msg.Timestamp
		if ts == "" {
			ts = "-"
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[%s %s]\n%s\n\n", role, ts, msg.Text)
	}
	if resp.FinalAssistantText != "" {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "--- final result ---\n%s\n", resp.FinalAssistantText)
	}
	return nil
}

func (g *group) runChatWait(cmd *cobra.Command, chatID string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}

	timeout, _ := cmd.Flags().GetDuration("timeout")
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	target, err := resolveChatTarget(ctx, c, chatID)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	baseline := ""
	if resp, err := c.GetChatTranscript(ctx, &pb.GetChatTranscriptRequest{
		SessionId:      target.SessionID,
		AgentSessionId: target.AgentSessionID,
	}); err == nil && resp.GetExists() {
		baseline = resp.GetFinalAssistantText()
	}

	// A chat that was already finished when wait began keeps the same final
	// assistant text on every poll, which is indistinguishable from a freshly
	// sent follow-up whose new answer has not landed yet. Suppress the baseline
	// result only during an initial grace window long enough for a real
	// follow-up to flip the chat to a working state; after the window an
	// unchanged, non-working chat was already done, so return its result rather
	// than sleeping until --timeout.
	const (
		pollInterval  = 3 * time.Second
		baselineGrace = 12 * time.Second
	)
	waitStart := time.Now()
	for {
		baselineGraceExpired := time.Since(waitStart) >= baselineGrace
		done, result, err := chatWaitTick(ctx, c, target, baseline, baselineGraceExpired)
		if err != nil {
			if ctx.Err() != nil {
				return chatWaitTimeout(cmd, c, target, baseline, chatID, timeout, asJSON)
			}
			return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("wait: %w", err))
		}
		if done {
			if asJSON {
				return cliutil.EmitJSON(cmd, newChatWaitJSON(target.AgentSessionID, chatWaitLiveness(ctx, c, target), timeout, false, result))
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), result)
			return nil
		}

		select {
		case <-ctx.Done():
			return chatWaitTimeout(cmd, c, target, baseline, chatID, timeout, asJSON)
		case <-time.After(pollInterval):
		}
	}
}

// chatWaitTimeout runs one final check after the wait context expired. A chat
// that was already finished when wait began keeps its final text equal to the
// baseline, which the grace window deliberately suppresses; a --timeout shorter
// than that window (e.g. `boss chat wait --timeout 5s`) would otherwise report a
// timeout even though the result is already available. Treat the grace window as
// expired and consult the chat once more with a fresh short context: if it is no
// longer working, print its result instead of reporting a timeout. A still-
// working follow-up reports the timeout as before.
func chatWaitTimeout(cmd *cobra.Command, c interface {
	GetChatStatuses(context.Context, string) ([]*pb.ChatStatusEntry, error)
	GetChatTranscript(context.Context, *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
}, target chatTarget, baseline, chatID string, timeout time.Duration, asJSON bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if done, result, err := chatWaitTick(ctx, c, target, baseline, true); err == nil && done {
		if asJSON {
			return cliutil.EmitJSON(cmd, newChatWaitJSON(target.AgentSessionID, chatWaitLiveness(ctx, c, target), timeout, false, result))
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), result)
		return nil
	}
	// The three liveness discriminators the daemon already computes are what
	// separate a pane that is genuinely working from one whose only sign of
	// life is a spinner redraw. Without them a 30-minute wait ended with a
	// sentence that said only that it had ended.
	st := chatWaitLiveness(ctx, c, target)
	reasons := make([]string, 0, 2)
	// Surface the daemon's fail-loud reason (e.g. "codex rollout not yet
	// discovered for this chat") when the last read reported one, so a timeout
	// explains why the transcript never became readable.
	if resp, err := c.GetChatTranscript(ctx, &pb.GetChatTranscriptRequest{
		SessionId:      target.SessionID,
		AgentSessionId: target.AgentSessionID,
	}); err == nil && !resp.GetExists() && resp.GetReason() != "" {
		reasons = append(reasons, resp.GetReason())
	}
	if note := chatWaitLivenessNote(st); note != "" {
		reasons = append(reasons, note)
	}
	err := fmt.Errorf("timed out waiting for chat %s after %s", chatID, timeout)
	if len(reasons) > 0 {
		err = fmt.Errorf("timed out waiting for chat %s after %s: %s", chatID, timeout, strings.Join(reasons, "; "))
	}
	if asJSON {
		// The structured envelope is the stable surface; the prose above is
		// human-only and deliberately free to change.
		return cliutil.EmitJSONReportedFailure(cmd, newChatWaitJSON(target.AgentSessionID, st, timeout, true, ""), err)
	}
	return err
}

// chatWaitLiveness reads the chat's status entry for its liveness
// discriminators. Best effort by construction: a daemon too old to serve the
// call, or a target resolved from a chat id with no session, yields nil, and
// every consumer treats nil as "nothing is known" rather than as a settled
// state.
func chatWaitLiveness(ctx context.Context, c interface {
	GetChatStatuses(context.Context, string) ([]*pb.ChatStatusEntry, error)
}, target chatTarget) *pb.ChatStatusEntry {
	if target.SessionID == "" {
		return nil
	}
	statuses, err := c.GetChatStatuses(ctx, target.SessionID)
	if err != nil {
		return nil
	}
	for _, s := range statuses {
		if s.GetAgentSessionId() == target.AgentSessionID {
			return s
		}
	}
	return nil
}

// chatWaitLivenessNote explains a timeout in terms of the discriminators. It
// returns "" when nothing is known, so a caller never appends an empty clause.
func chatWaitLivenessNote(st *pb.ChatStatusEntry) string {
	if st == nil {
		return ""
	}
	var b strings.Builder
	if st.GetSpinnerPresent() {
		b.WriteString("a live spinner is present")
	} else {
		b.WriteString("no spinner is present")
	}
	switch {
	case st.GetLastOutputSeeded():
		// The seed is stamped when the daemon first sees a chat, and every chat
		// registered in one poll tick shares it — so an unseeded-looking
		// timestamp here would be a fabricated observation.
		b.WriteString(" and no substantive output has been observed yet (the timestamps are still the daemon's seed)")
	case st.GetLastSubstantiveOutputAt() != nil:
		fmt.Fprintf(&b, " and the last substantive output was at %s", cliutil.Rfc3339OrEmpty(st.GetLastSubstantiveOutputAt()))
	default:
		b.WriteString(" and no substantive-output timestamp is recorded")
	}
	return b.String()
}

// chatWaitJSON is the `boss chat wait --json` envelope, emitted on BOTH
// outcomes. On a timeout it goes to stdout and the command still exits
// non-zero, so `timed_out` — not the exit status — is the discriminator, and a
// driver reads the liveness fields to tell a spinning-but-idle pane from one
// still producing output.
type chatWaitJSON struct {
	ChatID string `json:"chat_id"`
	// Timeout is the --timeout value as a duration string ("30m0s").
	Timeout  string           `json:"timeout"`
	TimedOut bool             `json:"timed_out"`
	Result   string           `json:"result"`
	Liveness chatLivenessJSON `json:"liveness"`
}

// chatLivenessJSON carries the same three discriminators as a `boss chats
// --json` row, under the same names, so one vocabulary covers both surfaces.
// LivenessKnown is false when the status read produced nothing for this chat;
// without it every other field's zero value would read as a positive claim
// ("no spinner, never seeded") about a chat nothing is known about.
type chatLivenessJSON struct {
	Known                   bool   `json:"known"`
	Status                  string `json:"status"`
	SpinnerPresent          bool   `json:"spinner_present"`
	LastOutputAt            string `json:"last_output_at"`
	LastSubstantiveOutputAt string `json:"last_substantive_output_at"`
	LastOutputSeeded        bool   `json:"last_output_seeded"`
}

// newChatWaitJSON builds the wait envelope. agentSessionID must be the RESOLVED
// chat id (chatTarget.AgentSessionID), never the caller's raw positional: `wait`
// accepts <session-id|chat-id>, so echoing the argument back would put a session
// id under a key named `chat_id` and break a driver joining this envelope
// against `boss chats --json` or `boss new --json`.
func newChatWaitJSON(agentSessionID string, st *pb.ChatStatusEntry, timeout time.Duration, timedOut bool, result string) chatWaitJSON {
	env := chatWaitJSON{
		ChatID:   agentSessionID,
		Timeout:  timeout.String(),
		TimedOut: timedOut,
		Result:   result,
	}
	if st != nil {
		env.Liveness = chatLivenessJSON{
			Known:                   true,
			Status:                  display.ChatStatusName(st.GetStatus()),
			SpinnerPresent:          st.GetSpinnerPresent(),
			LastOutputAt:            cliutil.Rfc3339OrEmpty(st.GetLastOutputAt()),
			LastSubstantiveOutputAt: cliutil.Rfc3339OrEmpty(st.GetLastSubstantiveOutputAt()),
			LastOutputSeeded:        st.GetLastOutputSeeded(),
		}
	}
	return env
}

// chatWaitTick checks whether the chat is done. When the target was resolved
// from a session id it polls that session's scoped chat statuses before reading
// the transcript. The baseline is the chat's final assistant text captured
// before waiting began; while the transcript still matches it and the grace
// window has not expired, a follow-up answer may not have landed yet, so we
// keep waiting rather than return the stale previous result. Once the grace
// window has expired (baselineGraceExpired) an unchanged transcript means the
// chat was already finished when waiting began, so we return that result.
// Returns (done, finalText, err).
func chatWaitTick(ctx context.Context, c interface {
	GetChatStatuses(context.Context, string) ([]*pb.ChatStatusEntry, error)
	GetChatTranscript(context.Context, *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
}, target chatTarget, baselineFinal string, baselineGraceExpired bool) (bool, string, error) {
	if target.SessionID != "" {
		statuses, err := c.GetChatStatuses(ctx, target.SessionID)
		if err != nil && rpcerr.KindOf(err) != rpcerr.Unimplemented {
			return false, "", fmt.Errorf("get chat statuses: %w", err)
		}
		for _, s := range statuses {
			if s.AgentSessionId != target.AgentSessionID {
				continue
			}
			switch s.Status {
			case pb.ChatStatus_CHAT_STATUS_IDLE, pb.ChatStatus_CHAT_STATUS_QUESTION, pb.ChatStatus_CHAT_STATUS_STOPPED, pb.ChatStatus_CHAT_STATUS_LIMITED:
				// LIMITED is a settled state: a usage-capped chat produces no
				// further output until the cap resets, so treat it like IDLE and
				// return the transcript result rather than spinning until timeout.
				return chatWaitTranscriptDone(ctx, c, target, baselineFinal, baselineGraceExpired)
			case pb.ChatStatus_CHAT_STATUS_WORKING:
				return false, "", nil
			default: // CHAT_STATUS_UNSPECIFIED or future values
				return false, "", nil
			}
		}
	}

	return chatWaitTranscriptDone(ctx, c, target, baselineFinal, baselineGraceExpired)
}

func chatWaitTranscriptDone(ctx context.Context, c interface {
	GetChatTranscript(context.Context, *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
}, target chatTarget, baselineFinal string, baselineGraceExpired bool) (bool, string, error) {
	resp, err := c.GetChatTranscript(ctx, &pb.GetChatTranscriptRequest{
		SessionId:      target.SessionID,
		AgentSessionId: target.AgentSessionID,
	})
	if err != nil {
		return false, "", fmt.Errorf("get transcript: %w", err)
	}
	if resp.Exists && resp.FinalAssistantText != "" {
		// A follow-up that is still running leaves the final text equal to the
		// baseline, so returning it here would hand back the stale previous
		// result. Keep waiting through the grace window, but once it expires an
		// unchanged final means the chat was already finished when wait began,
		// so return that result instead of hanging until --timeout.
		if resp.FinalAssistantText == baselineFinal {
			if baselineGraceExpired {
				return true, resp.FinalAssistantText, nil
			}
			return false, "", nil
		}
		return true, resp.FinalAssistantText, nil
	}
	return false, "", nil
}
