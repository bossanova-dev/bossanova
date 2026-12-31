package daemoncaps

import (
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// DeviceVerificationRequiredReason is the fixed refusal reason bossd returns
// when encryption is required and a cloud request lacks an approved viewer device.
const DeviceVerificationRequiredReason = "verify this device in Security settings"

// ViewerCommandOriginMismatchReason is the ErrorInfo reason, in domain
// ErrorInfoDomain, bossd returns when asked to sign a viewer command for a
// cloud other than its own. Callers send such a command unsigned.
const ViewerCommandOriginMismatchReason = "VIEWER_COMMAND_ORIGIN_MISMATCH"

// ErrorInfoDomain is the ErrorInfo domain of bossd's machine-readable refusals.
const ErrorInfoDomain = "bossanova.dev"

// Admission describes what bossd's central admission check requires before
// running a cloud command or terminal frame when encryption is required.
type Admission int

const (
	// AdmitSystem allows bosso-originated housekeeping and the stated
	// trigger/webhook exception without a viewer signature.
	AdmitSystem Admission = iota
	// AdmitHeaderObserve allows observe arms without a viewer signature. Their
	// results carry headers plus sealed bodies; any other plaintext they send is
	// listed by bossd's command-result egress guard.
	AdmitHeaderObserve
	// AdmitSigned requires a valid viewer signature from an approved device.
	AdmitSigned
	// AdmitSignedSealed requires both a valid viewer signature and a sealed
	// command body.
	AdmitSignedSealed
)

func (a Admission) String() string {
	switch a {
	case AdmitSystem:
		return "system"
	case AdmitHeaderObserve:
		return "header-observe"
	case AdmitSigned:
		return "signed"
	case AdmitSignedSealed:
		return "signed-sealed"
	default:
		return "unknown"
	}
}

type admissionEntry struct {
	class  Admission
	reason string
	// sealed requires a sealed body even though the arm is admitted unsigned.
	sealed bool
}

var commandAdmission = admissionTable(commandOneof, map[protoreflect.Name]admissionEntry{
	"webhook":                          {class: AdmitSystem, reason: "bosso forwards verified webhooks to trigger local re-reads"},
	"command_cancel":                   {class: AdmitSystem, reason: "bosso cancels an in-flight command by command_id"},
	"device_roster_changed":            {class: AdmitSystem, reason: "bosso notifies daemon of a new user roster head; daemon fetches and verifies entries itself"},
	"device_join_requested":            {class: AdmitSystem, reason: "bosso notifies daemon of a new join request; daemon fetches and verifies it itself"},
	"organization_roster_head":         {class: AdmitSystem, reason: "bosso notifies daemon of a new organization roster head; daemon fetches and verifies entries itself"},
	"agent_credential_available":       {class: AdmitSystem, reason: "bosso notifies daemon to fetch a newly available encrypted credential"},
	"agent_credential_devices_changed": {class: AdmitSystem, reason: "bosso notifies daemon that credential device membership changed"},
	"launch_trigger_session":           {class: AdmitSystem, sealed: true, reason: "stated trigger exception; bosso launches a configured trigger session from the body its owner sealed"},
	"run_trigger_gate":                 {class: AdmitSystem, sealed: true, reason: "stated trigger exception; bosso runs a configured trigger gate from the body its owner sealed"},
	"sync_session_webhook_full_orgs":   {class: AdmitSystem, reason: "stated session-webhook exception; bosso syncs orgs with enabled FULL session webhooks"},
	"apply_agent_account_usage":        {class: AdmitSystem, reason: "bosso forwards peer-daemon usage snapshots sealed to the user content key"},
	"apply_agent_account_sync":         {class: AdmitSystem, reason: "bosso propagates synced agent-account status, priority and quarantine; the command carries no content or credentials"},
	"remove_synced_agent_account":      {class: AdmitSystem, reason: "bosso tells a member daemon to drop its local copy of a synced account the user deleted or excluded; the command carries ids only, no content or credentials"},
	"peer_message":                     {class: AdmitSystem, sealed: true, reason: "bosso carries a message between two computers of one person; only a holder of their content key can write one"},

	"list_repos":           {class: AdmitHeaderObserve},
	"check_session_moves":  {class: AdmitHeaderObserve},
	"list_agents":          {class: AdmitHeaderObserve},
	"list_repo_prs":        {class: AdmitHeaderObserve},
	"list_accounts":        {class: AdmitHeaderObserve},
	"get_repo":             {class: AdmitHeaderObserve},
	"get_repo_setup":       {class: AdmitHeaderObserve},
	"get_merge_order":      {class: AdmitHeaderObserve},
	"get_daemon_settings":  {class: AdmitHeaderObserve},
	"list_chats":           {class: AdmitHeaderObserve},
	"list_trashed_chats":   {class: AdmitHeaderObserve},
	"get_session_statuses": {class: AdmitHeaderObserve},
	"list_check_snapshots": {class: AdmitHeaderObserve},
	"list_plugins":         {class: AdmitHeaderObserve},
	"repair_doctor":        {class: AdmitHeaderObserve},
	"get_chat_statuses":    {class: AdmitHeaderObserve},
	"list_agent_models":    {class: AdmitHeaderObserve},
	"list_addable_agents":  {class: AdmitHeaderObserve},
	"get_daemon_software":  {class: AdmitHeaderObserve},
	"list_session_labels":  {class: AdmitHeaderObserve},
	// Handler verifies viewer_signature itself (consuming its nonce once) and
	// returns only a box sealed to that approved viewer device.
	"get_proof_page_key": {class: AdmitHeaderObserve},

	"broadcast":            {class: AdmitSignedSealed},
	"create_session":       {class: AdmitSignedSealed},
	"send_chat_message":    {class: AdmitSignedSealed},
	"answer_chat_question": {class: AdmitSignedSealed},
	"answer_human_task":    {class: AdmitSignedSealed},
	"create_cron_job":      {class: AdmitSignedSealed},
	"update_cron_job":      {class: AdmitSignedSealed},
	"create_note":          {class: AdmitSignedSealed},
	"update_note":          {class: AdmitSignedSealed},
	"add_account":          {class: AdmitSignedSealed},
	"update_account":       {class: AdmitSignedSealed},
	"save_agent":           {class: AdmitSignedSealed},

	"read_chat_file":            {class: AdmitSigned},
	"start_agent_sign_in":       {class: AdmitSigned},
	"get_agent_sign_in":         {class: AdmitHeaderObserve},
	"submit_agent_sign_in_code": {class: AdmitSigned},
	"cancel_agent_sign_in":      {class: AdmitSigned},
	"attach":                    {class: AdmitSigned},
	"list_tracker_issues":       {class: AdmitSigned},
	"get_chat_transcript":       {class: AdmitSigned},
	"list_cron_jobs":            {class: AdmitSigned},
	"get_cron_job":              {class: AdmitSigned},
	"list_github_callbacks":     {class: AdmitSigned},
	"get_note":                  {class: AdmitSigned},
	"list_notes":                {class: AdmitSigned},
	"stop":                      {class: AdmitSigned},
	"pause":                     {class: AdmitSigned},
	"resume":                    {class: AdmitSigned},
	"transfer":                  {class: AdmitSigned},
	"wake_chat":                 {class: AdmitSigned},
	"merge":                     {class: AdmitSigned},
	"archive":                   {class: AdmitSigned},
	"record_chat":               {class: AdmitSigned},
	"delete_chat":               {class: AdmitSigned},
	"restore_chat":              {class: AdmitSigned},
	"switch_account":            {class: AdmitSigned},
	"update_repo":               {class: AdmitSigned},
	"update_daemon_settings":    {class: AdmitSigned},
	"remove_repo":               {class: AdmitSigned},
	"delete_cron_job":           {class: AdmitSigned},
	"run_cron_job_now":          {class: AdmitSigned},
	"refresh_account":           {class: AdmitSigned},
	"remove_account":            {class: AdmitSigned},
	"remove_agent":              {class: AdmitSigned},
	"update_daemon_software":    {class: AdmitSigned},
	"restart_daemon":            {class: AdmitSigned},
	"test_account":              {class: AdmitSigned},
	"close_session":             {class: AdmitSigned},
	"resurrect_session":         {class: AdmitSigned},
	"remove_session":            {class: AdmitSigned},
	"empty_trash":               {class: AdmitSigned},
	"retry_session":             {class: AdmitSigned},
	"update_session":            {class: AdmitSigned},
	"link_session_pr":           {class: AdmitSigned},
	"update_chat_title":         {class: AdmitSigned},
	"report_chat_status":        {class: AdmitSigned},
	"create_github_callback":    {class: AdmitSigned},
	"delete_github_callback":    {class: AdmitSigned},
	"delete_note":               {class: AdmitSigned},
	"move_session":              {class: AdmitSigned},
	"dismiss_session_alert":     {class: AdmitSigned},
	"resume_session_run":        {class: AdmitSigned},
	"mark_draft_ready":          {class: AdmitSigned},
	"operator_merge_session":    {class: AdmitSigned},
	"run_merge_order":           {class: AdmitSigned},
	"send_back_to_repair":       {class: AdmitSigned},
	"get_session_timeline":      {class: AdmitSigned},
	"stop_chat":                 {class: AdmitSigned},
	"withdraw_held_reply":       {class: AdmitSigned},
	"cancel_human_task":         {class: AdmitSigned},
	"assign_human_task":         {class: AdmitSigned},
	"start_session_serve":       {class: AdmitSigned},
	"stop_session_serve":        {class: AdmitSigned},
	"create_session_label":      {class: AdmitSigned},
	"update_session_label":      {class: AdmitSigned},
	"delete_session_label":      {class: AdmitSigned},
	"set_session_labels":        {class: AdmitSigned},
})

var terminalAdmission = admissionTable(terminalOneof, map[protoreflect.Name]admissionEntry{
	"ready": {class: AdmitSystem, reason: "stream plumbing; carries no content"},
	"ping":  {class: AdmitSystem, reason: "stream keepalive plumbing; carries no content"},
	"close": {class: AdmitSystem, reason: "stream teardown plumbing; carries no content"},

	"attach":        {class: AdmitSignedSealed},
	"input":         {class: AdmitSignedSealed},
	"resize":        {class: AdmitSignedSealed},
	"upload_start":  {class: AdmitSignedSealed},
	"upload_chunk":  {class: AdmitSignedSealed},
	"upload_finish": {class: AdmitSignedSealed},
	"upload_cancel": {class: AdmitSignedSealed},
})

func admissionTable(oneof protoreflect.OneofDescriptor, entries map[protoreflect.Name]admissionEntry) map[protoreflect.FieldNumber]admissionEntry {
	table := make(map[protoreflect.FieldNumber]admissionEntry, len(entries))
	for name, entry := range entries {
		field := oneof.Fields().ByName(name)
		if field == nil {
			panic(fmt.Sprintf("unknown %s arm %s", oneof.FullName(), name))
		}
		if entry.class == AdmitSystem && entry.reason == "" {
			panic(fmt.Sprintf("system admission arm %s requires a reason", name))
		}
		table[field.Number()] = entry
	}
	return table
}

// RequiresSealedBody reports whether bossd's encryption-required admission
// must see a sealed body on cmd: every signed-sealed arm, plus the unsigned
// trigger arms, whose plaintext bodies only a hostile bosso would send.
func RequiresSealedBody(cmd *pb.OrchestratorCommand) bool {
	if AdmissionOf(cmd) == AdmitSignedSealed {
		return true
	}
	field := cmd.ProtoReflect().WhichOneof(commandOneof)
	return field != nil && commandAdmission[field.Number()].sealed
}

// AdmissionOf classifies a cloud-sent command for bossd's encryption-required
// admission gate. An unset, nil, or unclassified arm fails closed as
// AdmitSignedSealed.
func AdmissionOf(cmd *pb.OrchestratorCommand) Admission {
	if cmd == nil {
		return AdmitSignedSealed
	}
	return messageAdmission(cmd.ProtoReflect(), commandOneof, commandAdmission)
}

// TerminalAdmissionOf classifies a cloud-sent terminal message for bossd's
// encryption-required admission gate. An unset, nil, or unclassified arm fails
// closed as AdmitSignedSealed.
func TerminalAdmissionOf(msg *pb.TerminalClientMessage) Admission {
	if msg == nil {
		return AdmitSignedSealed
	}
	return messageAdmission(msg.ProtoReflect(), terminalOneof, terminalAdmission)
}

func messageAdmission(msg protoreflect.Message, oneof protoreflect.OneofDescriptor, table map[protoreflect.FieldNumber]admissionEntry) Admission {
	field := msg.WhichOneof(oneof)
	if field == nil {
		return AdmitSignedSealed
	}
	entry, ok := table[field.Number()]
	if !ok {
		return AdmitSignedSealed
	}
	return entry.class
}
