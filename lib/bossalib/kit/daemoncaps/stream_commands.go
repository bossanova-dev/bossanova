package daemoncaps

import (
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// legacyCommandCeiling is the highest OrchestratorCommand.cmd field number a
// daemon that advertises no supported commands is assumed to dispatch. Every
// daemon built before DaemonSnapshot.supported_command_fields stops at
// run_trigger_gate (65); fields 68-70 arrived after it, and such a daemon drops
// them without a reply.
const legacyCommandCeiling = 65

var commandOneof = (&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd")

// StreamCommands lists every OrchestratorCommand.cmd field number this build
// implements. A daemon advertises it as DaemonSnapshot.supported_command_fields; its
// dispatcher has a case for each, which its tests hold it to.
func StreamCommands() []int32 {
	fields := commandOneof.Fields()
	out := make([]int32, 0, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		out = append(out, int32(fields.Get(i).Number()))
	}
	return out
}

// StreamCommandSet is the set of stream commands one daemon dispatches. The
// zero value is a daemon that advertised none.
type StreamCommandSet struct {
	fields map[protoreflect.FieldNumber]struct{}
}

// NewStreamCommandSet builds the set a daemon advertised. An empty list is a
// daemon that predates the advertisement.
func NewStreamCommandSet(advertised []int32) StreamCommandSet {
	if len(advertised) == 0 {
		return StreamCommandSet{}
	}
	fields := make(map[protoreflect.FieldNumber]struct{}, len(advertised))
	for _, f := range advertised {
		fields[protoreflect.FieldNumber(f)] = struct{}{}
	}
	return StreamCommandSet{fields: fields}
}

// Drops reports whether the daemon would drop cmd without a reply: cmd sets a
// command the daemon does not list, or, for a daemon that lists none, one newer
// than legacyCommandCeiling. A command that sets no known arm is not judged.
func (s StreamCommandSet) Drops(cmd *pb.OrchestratorCommand) bool {
	fd := cmd.ProtoReflect().WhichOneof(commandOneof)
	if fd == nil {
		return false
	}
	return !s.SupportsField(int32(fd.Number()))
}

// SupportsField checks one advertised command field without a wire message.
func (s StreamCommandSet) SupportsField(field int32) bool {
	if s.fields == nil {
		return field > 0 && field <= legacyCommandCeiling
	}
	_, ok := s.fields[protoreflect.FieldNumber(field)]
	return ok
}

// UnsupportedCommandText is what an operator reads when a daemon is too old for
// the command they sent. hostname may be empty.
func UnsupportedCommandText(hostname string) string {
	if hostname == "" {
		return "this machine's boss is too old to do this from here"
	}
	return fmt.Sprintf("boss on %s is too old to do this from here", hostname)
}

// SessionPoolsUnsupportedText is what an operator reads when the machine they
// start a session or chat on is too old to honour a pool choice. The session is
// not created: the machine would run it on the default pool instead. hostname
// may be empty.
func SessionPoolsUnsupportedText(hostname string) string {
	if hostname == "" {
		return "this machine's boss is too old to run a session on a chosen pool; update it, or start the session without a pool"
	}
	return fmt.Sprintf("boss on %s is too old to run a session on a chosen pool; update it, or start the session without a pool", hostname)
}

// CronTargetChatUnsupportedText refuses a chat-target cron job for a daemon
// too old to post into a chat.
func CronTargetChatUnsupportedText(hostname string) string {
	if hostname == "" {
		return "this machine's boss is too old to wake a chat on a schedule; update it, or make the job start a new session"
	}
	return fmt.Sprintf("boss on %s is too old to wake a chat on a schedule; update it, or make the job start a new session", hostname)
}

// RepoSubagentPoolUnsupportedText is what an operator reads when the machine
// they set a repository's default subagent pool on is too old to store it. The
// setting is not changed. hostname may be empty.
func RepoSubagentPoolUnsupportedText(hostname string) string {
	if hostname == "" {
		return "this machine's boss is too old to keep a default subagent pool for a repository; update it first"
	}
	return fmt.Sprintf("boss on %s is too old to keep a default subagent pool for a repository; update it first", hostname)
}

// UpstreamAddNeedsEncryptionText is what an operator reads when the web asks a
// machine to add a third-party model key while its Encryption required switch is
// off. The key would reach the machine, but the web refuses to send one to a
// machine that does not require encryption, and the machine refuses it too.
// hostname may be empty.
func UpstreamAddNeedsEncryptionText(hostname string) string {
	where := "this machine"
	if hostname != "" {
		where = hostname
	}
	return fmt.Sprintf("a third-party model key can only be added from the web when Encryption required is on for %s, "+
		"so the key stays sealed end to end; turn it on in the daemon's settings in the web app "+
		"(or run `boss settings --encryption-required` on it), or add the key with the CLI or TUI: "+
		"boss account add claude --preset <preset>", where)
}

// UpstreamAddUnsealedText is what bossd answers a third-party model key that did
// not arrive in a sealed command body. Whatever relayed it saw the key, so it is
// refused and the key should be treated as exposed.
const UpstreamAddUnsealedText = "a third-party model key must arrive sealed end to end and this one did not, so nothing was stored; " +
	"add the key with the CLI or TUI on the machine instead: boss account add claude --preset <preset>"

// AgentVariableUnsealedText is the same refusal for an added agent's key.
const AgentVariableUnsealedText = "an agent’s key must arrive sealed end to end and this one did not, so nothing was stored; " +
	"treat it as exposed, and add the agent from an approved device"
