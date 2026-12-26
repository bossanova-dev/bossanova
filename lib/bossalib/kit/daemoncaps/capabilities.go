// Package daemoncaps guards optional daemon features across client/daemon version skew.
package daemoncaps

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MergeExpectedHeadSHA identifies support for enforcing a merge head pin.
const MergeExpectedHeadSHA = "merge_session.expected_head_sha"

// CreateSessionPolicyRef identifies support for a trial verify policy ref on
// create. A daemon without it drops the ref and creates a verify-only session
// that judges under the base policy and may merge.
const CreateSessionPolicyRef = "create_session.policy_ref"

// SealedCommandBodies identifies support for opening sealed_body on relayed
// OrchestratorCommand arms. A daemon without it would ignore sealed_body and
// run the command with empty body fields.
const SealedCommandBodies = "sealed_command_bodies"

// SealedUserCommands identifies support for opening sealed_body on user-scoped
// OrchestratorCommand arms (such as AddAgentAccountCommand,
// UpdateAgentAccountCommand and ApplyAgentAccountUsageCommand). Older daemons
// advertising only SealedCommandBodies do not know those sealed_body fields and
// would act on empty plaintext fields instead.
const SealedUserCommands = "sealed_user_commands"

// SealedNoteCommands identifies support for opening sealed_body on repository
// note arms (CreateNoteCommand and UpdateNoteCommand). Older daemons
// advertising only SealedCommandBodies do not know those sealed_body fields:
// a sealed create would fail with an empty body and a sealed update would
// report success without changing the body.
const SealedNoteCommands = "sealed_note_commands"

// AgentAccountUpstreamProfile identifies support for third-party upstream
// account credentials. A daemon without it stores the profile as a Claude
// OAuth token and sends the vendor key to Anthropic.
const AgentAccountUpstreamProfile = "agent_account.upstream_profile"

// AgentAccountUpstreamPool identifies support for adding a key to a third-party
// pool by name: the daemon fills the endpoint, auth scheme and model map from
// the pool's stored profile and refuses an unknown pool name unless the request
// says it is a new pool. A daemon with only AgentAccountUpstreamProfile rejects
// that request. Credential sync also reads it as "opens third-party profile
// blobs", since this capability shipped with the profile credential kind; a
// daemon must never advertise it without that.
const AgentAccountUpstreamPool = "agent_account.upstream_pool"

// SessionPools identifies support for a session's or chat's main-agent pool and
// subagent pool (CreateSessionRequest.pool and subagent_pool, RecordChatRequest.
// pool and subagent_pool). A daemon without it drops the fields and starts the
// session on the default Anthropic pool, so a caller that asked for a vendor
// pool must be refused instead.
const SessionPools = "session.pools"

// CronTargetChat identifies support for a cron job that posts into an existing
// chat (target_chat_id). A daemon without it drops the field and would start a
// new session on every fire, so a caller that named a chat must be refused.
const CronTargetChat = "cron_job.target_chat"

// requiredFeatures names each capability's feature and the call a refusal skips.
var requiredFeatures = map[string][2]string{
	MergeExpectedHeadSHA:        {"the merge head pin", "merge"},
	CreateSessionPolicyRef:      {"trial verify policy refs", "session create"},
	SealedCommandBodies:         {"sealed command bodies", "sealed command"},
	SealedUserCommands:          {"sealed user-scoped command bodies", "sealed command"},
	SealedNoteCommands:          {"sealed repository note bodies", "sealed command"},
	AgentAccountUpstreamProfile: {"third-party upstream accounts", "account credential write"},
	AgentAccountUpstreamPool:    {"adding a key to a third-party pool by name", "account credential write"},
	SessionPools:                {"choosing a session's main-agent and subagent pools", "session create"},
	CronTargetChat:              {"scheduled jobs that wake an existing chat", "cron job write"},
}

// Prober is the capability RPC implemented by a daemon client.
type Prober interface {
	GetDaemonCapabilities(context.Context, *connect.Request[pb.GetDaemonCapabilitiesRequest]) (*connect.Response[pb.GetDaemonCapabilitiesResponse], error)
}

// Require refuses a feature unless the running daemon explicitly advertises it.
func Require(ctx context.Context, probe Prober, capability string) error {
	feature := requiredFeatures[capability]
	resp, err := probe.GetDaemonCapabilities(ctx, connect.NewRequest(&pb.GetDaemonCapabilitiesRequest{}))
	if err != nil && connect.CodeOf(err) != connect.CodeUnimplemented {
		return fmt.Errorf("probe bossd capabilities; %s was not attempted: %w", feature[1], err)
	}
	if err == nil && slices.Contains(resp.Msg.GetCapabilities(), capability) {
		return nil
	}
	return connect.NewError(connect.CodeUnimplemented, fmt.Errorf("running bossd does not support %s (%s); %s was not attempted; restart or upgrade bossd to match this client", feature[0], capability, feature[1]))
}

// RequireForAgentAccountCredential refuses to send a third-party upstream profile
// to a daemon that does not advertise AgentAccountUpstreamProfile, and an
// add-a-key-to-a-pool request to one that does not advertise
// AgentAccountUpstreamPool. provider is empty when the caller does not know it,
// as on refresh. Any other credential needs no probe.
func RequireForAgentAccountCredential(ctx context.Context, probe Prober, provider string, credential []byte) error {
	if agentcred.DeclaresUpstreamAdd(credential) {
		return Require(ctx, probe, AgentAccountUpstreamPool)
	}
	if !agentcred.DeclaresUpstreamProfile(credential) && (provider != "claude" || !agentcred.IsUpstreamProfileBlob(credential)) {
		return nil
	}
	return Require(ctx, probe, AgentAccountUpstreamProfile)
}
