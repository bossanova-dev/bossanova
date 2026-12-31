package daemoncaps

import (
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// CommandTargetField identifies an object acted on by a command. Optional fields
// are resolved whenever present; their absence does not invent an authority.
type CommandTargetField struct {
	Field protoreflect.Name
	// Companion completes a composite repository name (owner/name).
	Companion protoreflect.Name
	Kind      string
	Optional  bool
}

// CommandTargets describes all local objects and machine authority required by an arm.
type CommandTargets struct {
	Fields  []CommandTargetField
	Machine bool
	Fanout  bool
}

var commandTargets = targetTable(map[protoreflect.Name]CommandTargets{
	"stop":     {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"pause":    {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"resume":   {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"transfer": {Fields: []CommandTargetField{{Field: "session_id", Kind: "transfer", Optional: false}}},
	// Webhooks are locally verified re-read hints, not object mutations.
	"webhook":                          {},
	"attach":                           {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"wake_chat":                        {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"merge":                            {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"archive":                          {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"record_chat":                      {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: true}}},
	"delete_chat":                      {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"create_session":                   {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}, {Field: "account_id", Kind: "account", Optional: true}}},
	"list_repos":                       {},
	"list_agents":                      {},
	"list_repo_prs":                    {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"list_tracker_issues":              {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"get_chat_transcript":              {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: true}, {Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"send_chat_message":                {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"answer_chat_question":             {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"stop_chat":                        {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"withdraw_held_reply":              {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"read_chat_file":                   {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"answer_human_task":                {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"cancel_human_task":                {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"assign_human_task":                {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"switch_account":                   {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "agent_session_id", Kind: "chat", Optional: true}, {Field: "account_id", Kind: "account", Optional: true}}, Machine: true},
	"list_accounts":                    {Machine: true},
	"get_repo":                         {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"get_repo_setup":                   {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"check_session_moves":              {Fields: []CommandTargetField{{Field: "session_ids", Kind: "session", Optional: true}}},
	"peer_message":                     {Machine: true},
	"get_merge_order":                  {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"run_merge_order":                  {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"update_repo":                      {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"get_daemon_settings":              {Machine: true},
	"update_daemon_settings":           {Machine: true},
	"remove_repo":                      {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}}},
	"list_cron_jobs":                   {},
	"create_cron_job":                  {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}, {Field: "target_chat_id", Kind: "chat", Optional: true}}},
	"update_cron_job":                  {Fields: []CommandTargetField{{Field: "id", Kind: "cron", Optional: false}, {Field: "target_chat_id", Kind: "chat", Optional: true}}},
	"delete_cron_job":                  {Fields: []CommandTargetField{{Field: "id", Kind: "cron", Optional: false}}},
	"run_cron_job_now":                 {Fields: []CommandTargetField{{Field: "id", Kind: "cron", Optional: false}}},
	"add_account":                      {Machine: true},
	"refresh_account":                  {Fields: []CommandTargetField{{Field: "id", Kind: "account"}}, Machine: true},
	"update_account":                   {Fields: []CommandTargetField{{Field: "id", Kind: "account"}}, Machine: true},
	"remove_account":                   {Fields: []CommandTargetField{{Field: "id", Kind: "account"}}, Machine: true},
	"test_account":                     {Fields: []CommandTargetField{{Field: "id", Kind: "account"}}, Machine: true},
	"list_chats":                       {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"list_trashed_chats":               {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"restore_chat":                     {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"get_session_statuses":             {Fields: []CommandTargetField{{Field: "session_ids", Kind: "session", Optional: true}}},
	"list_check_snapshots":             {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"list_plugins":                     {},
	"get_cron_job":                     {Fields: []CommandTargetField{{Field: "id", Kind: "cron", Optional: false}}},
	"repair_doctor":                    {},
	"close_session":                    {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"resurrect_session":                {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"remove_session":                   {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"empty_trash":                      {Fanout: true},
	"retry_session":                    {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"update_session":                   {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"link_session_pr":                  {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"update_chat_title":                {Fields: []CommandTargetField{{Field: "agent_session_id", Kind: "chat", Optional: false}}},
	"report_chat_status":               {Fields: []CommandTargetField{{Field: "reports", Kind: "chat", Optional: true}}},
	"create_github_callback":           {Fields: []CommandTargetField{{Field: "target_chat_id", Kind: "chat", Optional: false}, {Field: "repo_owner", Companion: "repo_name", Kind: "repo-name", Optional: false}}},
	"list_github_callbacks":            {Fields: []CommandTargetField{{Field: "target_chat_id", Kind: "chat", Optional: true}, {Field: "repo_owner", Companion: "repo_name", Kind: "repo-name", Optional: true}}},
	"delete_github_callback":           {Fields: []CommandTargetField{{Field: "id", Kind: "callback", Optional: false}, {Field: "expect_target_chat_id", Kind: "chat", Optional: true}}},
	"create_note":                      {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: false}, {Field: "session_id", Kind: "session", Optional: true}, {Field: "chat_id", Kind: "chat", Optional: true}}},
	"get_note":                         {Fields: []CommandTargetField{{Field: "id", Kind: "note", Optional: false}}},
	"list_notes":                       {Fields: []CommandTargetField{{Field: "repo_id", Kind: "repo", Optional: true}, {Field: "session_id", Kind: "session", Optional: true}, {Field: "chat_id", Kind: "chat", Optional: true}}},
	"update_note":                      {Fields: []CommandTargetField{{Field: "id", Kind: "note", Optional: false}}},
	"delete_note":                      {Fields: []CommandTargetField{{Field: "id", Kind: "note", Optional: false}}},
	"broadcast":                        {Fanout: true},
	"get_chat_statuses":                {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"command_cancel":                   {},
	"move_session":                     {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}, {Field: "repo_id", Kind: "repo", Optional: true}}},
	"launch_trigger_session":           {Fields: []CommandTargetField{{Field: "repo_origin_url", Kind: "trigger", Optional: false}}},
	"run_trigger_gate":                 {Fields: []CommandTargetField{{Field: "repo_origin_url", Kind: "trigger", Optional: false}}},
	"dismiss_session_alert":            {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"resume_session_run":               {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"mark_draft_ready":                 {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"operator_merge_session":           {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"apply_agent_account_sync":         {Fields: []CommandTargetField{{Field: "local_agent_account_id", Kind: "account"}, {Field: "synced_agent_account_id", Kind: "account"}}, Machine: true},
	"remove_synced_agent_account":      {Fields: []CommandTargetField{{Field: "local_agent_account_id", Kind: "account"}, {Field: "synced_agent_account_id", Kind: "account"}}, Machine: true},
	"apply_agent_account_usage":        {Fields: []CommandTargetField{{Field: "local_agent_account_id", Kind: "account"}}, Machine: true},
	"agent_credential_available":       {Fields: []CommandTargetField{{Field: "local_agent_account_id", Kind: "account"}, {Field: "synced_agent_account_id", Kind: "account"}}},
	"agent_credential_devices_changed": {},
	"device_roster_changed":            {},
	"organization_roster_head":         {},
	"device_join_requested":            {},
	"sync_session_webhook_full_orgs":   {},
	"send_back_to_repair":              {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"get_session_timeline":             {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"list_agent_models":                {},
	"list_addable_agents":              {Machine: true},
	"save_agent":                       {Machine: true},
	"remove_agent":                     {Machine: true},
	"get_daemon_software":              {Machine: true},
	"update_daemon_software":           {Machine: true},
	"restart_daemon":                   {Machine: true},
	"start_agent_sign_in":              {Machine: true},
	"get_agent_sign_in":                {Machine: true},
	"submit_agent_sign_in_code":        {Machine: true},
	"cancel_agent_sign_in":             {Machine: true},
	"start_session_serve":              {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"stop_session_serve":               {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"list_session_labels":              {},
	"create_session_label":             {Machine: true},
	"update_session_label":             {Machine: true},
	"delete_session_label":             {Machine: true},
	"set_session_labels":               {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
	"get_proof_page_key":               {Fields: []CommandTargetField{{Field: "session_id", Kind: "session", Optional: false}}},
})

func targetTable(names map[protoreflect.Name]CommandTargets) map[protoreflect.FieldNumber]CommandTargets {
	table := make(map[protoreflect.FieldNumber]CommandTargets, len(names))
	for name, target := range names {
		arm := commandOneof.Fields().ByName(name)
		if arm == nil {
			panic(fmt.Sprintf("unknown command target arm %s", name))
		}
		for _, field := range target.Fields {
			if field.Companion != "" && arm.Message().Fields().ByName(field.Companion) == nil {
				panic(fmt.Sprintf("unknown target companion %s.%s", name, field.Companion))
			}
			if arm.Message().Fields().ByName(field.Field) == nil {
				panic(fmt.Sprintf("unknown target field %s.%s", name, field.Field))
			}
		}
		table[arm.Number()] = target
	}
	return table
}

// OrchestratorCommandTargets returns the complete target declaration. Unknown
// arms have no declaration and must be refused by the daemon.
func OrchestratorCommandTargets(cmd *pb.OrchestratorCommand) (CommandTargets, bool) {
	field := cmd.ProtoReflect().WhichOneof(commandOneof)
	if field == nil {
		return CommandTargets{}, false
	}
	target, ok := commandTargets[field.Number()]
	// Do not expose the shared descriptor table's backing slice to consumers.
	target.Fields = append([]CommandTargetField(nil), target.Fields...)
	return target, ok
}
