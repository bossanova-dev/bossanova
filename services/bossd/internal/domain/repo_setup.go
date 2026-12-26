package domain

type RepoSetupSource string

const (
	RepoSetupSourceDefault      RepoSetupSource = "default"
	RepoSetupSourceDetected     RepoSetupSource = "detected"
	RepoSetupSourceSkillsConfig RepoSetupSource = "skills_config"
	RepoSetupSourceRepoSettings RepoSetupSource = "repo_settings"
	RepoSetupSourceCronJobs     RepoSetupSource = "cron_jobs"
)

const (
	RepoSetupKeyTrackerStates          = "tracker_states"
	RepoSetupKeyTrackerLabels          = "tracker_labels"
	RepoSetupKeyTrackerRepository      = "tracker_repository"
	RepoSetupKeyTrackerTeamKey         = "tracker_team_key"
	RepoSetupKeyTrackerTeams           = "tracker_teams"
	RepoSetupKeyTracker                = "tracker"
	RepoSetupKeyTrackerTeam            = "tracker_team"
	RepoSetupKeyTrackerMCPServer       = "tracker_mcp_server"
	RepoSetupKeyTrackerReadiness       = "tracker_readiness"
	RepoSetupKeyMergePolicy            = "merge_policy"
	RepoSetupKeyCommandBuild           = "command_build"
	RepoSetupKeyCommandTest            = "command_test"
	RepoSetupKeyCommandLint            = "command_lint"
	RepoSetupKeyProofPublisher         = "proof_publisher"
	RepoSetupKeySetupScript            = "setup_script"
	RepoSetupKeyServeScript            = "serve_script"
	RepoSetupKeyStages                 = "stages"
	RepoSetupKeyMergeStrategy          = "merge_strategy"
	RepoSetupKeyCanAutoMerge           = "can_auto_merge"
	RepoSetupKeyCanAutoMergeDependabot = "can_auto_merge_dependabot"
	RepoSetupKeyCanAutoRepair          = "can_auto_repair"
	RepoSetupKeyIsTrusted              = "is_trusted"
)

var SkillConfigSetupFieldKeys = []string{
	RepoSetupKeyTracker,
	RepoSetupKeyTrackerTeam,
	RepoSetupKeyCommandBuild,
	RepoSetupKeyCommandTest,
	RepoSetupKeyCommandLint,
	RepoSetupKeyProofPublisher,
}

var RepoSetupFieldKeys = []string{
	RepoSetupKeyTracker,
	RepoSetupKeyTrackerTeam,
	RepoSetupKeyCommandBuild,
	RepoSetupKeyCommandTest,
	RepoSetupKeyCommandLint,
	RepoSetupKeyProofPublisher,
	RepoSetupKeySetupScript,
	RepoSetupKeyServeScript,
	RepoSetupKeyStages,
	RepoSetupKeyMergeStrategy,
	RepoSetupKeyCanAutoMerge,
	RepoSetupKeyCanAutoMergeDependabot,
	RepoSetupKeyCanAutoRepair,
	RepoSetupKeyIsTrusted,
}

type RepoSetupRequest struct {
	Dir             string
	HasLinearKey    bool
	TrackerOverride string
	Home            string
}

type RepoSetupField struct {
	Key          string
	Value        string
	Source       RepoSetupSource
	ErrorMessage string
}

func SkillConfigSetupErrorFields(errMsg string) []RepoSetupField {
	fields := make([]RepoSetupField, len(SkillConfigSetupFieldKeys))
	for i, key := range SkillConfigSetupFieldKeys {
		fields[i] = RepoSetupField{
			Key:          key,
			ErrorMessage: errMsg,
		}
	}
	return fields
}
