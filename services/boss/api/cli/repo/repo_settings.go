package repo

import (
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// repoSettings is the CLI's explicit allowlist: protobuf repos contain secrets.
type repoSettings struct {
	ID                                string            `json:"id"`
	DisplayName                       string            `json:"displayName"`
	LocalPath                         string            `json:"localPath"`
	OriginURL                         string            `json:"originUrl"`
	DefaultBaseBranch                 string            `json:"defaultBaseBranch"`
	CanAutoMerge                      bool              `json:"canAutoMerge"`
	CanAutoMergeDependabot            bool              `json:"canAutoMergeDependabot"`
	CanAutoRepair                     bool              `json:"canAutoRepair"`
	LookAfterPRs                      lookAfterSettings `json:"lookAfterPrs"`
	ShouldArchiveSessionsAfterMerge   bool              `json:"shouldArchiveSessionsAfterMerge"`
	CanAutoDeleteBranches             bool              `json:"canAutoDeleteBranches"`
	ShouldKeepBranchesCurrent         bool              `json:"shouldKeepBranchesCurrent"`
	ShouldArchiveSessionsAfterPRClose bool              `json:"shouldArchiveSessionsAfterPrClose"`
	ShouldArchiveIdleSessions         bool              `json:"shouldArchiveIdleSessions"`
	ShouldCopyEnvFiles                bool              `json:"shouldCopyEnvFiles"`
	ShouldStackSameCode               *bool             `json:"shouldStackSameCode,omitempty"`
	MergeStrategy                     string            `json:"mergeStrategy"`
	WorktreeBaseDir                   string            `json:"worktreeBaseDir"`
	DefaultSubagentPool               string            `json:"defaultSubagentPool"`
	SetupScript                       *string           `json:"setupScript"`
	ServeScript                       *string           `json:"serveScript"`
	SentryOrg                         string            `json:"sentryOrg"`
	HasLinearAPIKey                   bool              `json:"hasLinearApiKey"`
	HasSentryAuthToken                bool              `json:"hasSentryAuthToken"`
	IsTrusted                         *bool             `json:"isTrusted,omitempty"`
	// TrackerKeyNames is absent for a cloud client, whose repos do not carry it.
	TrackerKeyNames []string `json:"trackerKeyNames,omitzero"`
}

func repoSettingsFor(c Client, r *pb.Repo) repoSettings {
	result := repoSettings{
		ID: r.Id, DisplayName: r.DisplayName, LocalPath: r.LocalPath, OriginURL: r.OriginUrl,
		DefaultBaseBranch: r.DefaultBaseBranch, CanAutoMerge: r.CanAutoMerge,
		CanAutoMergeDependabot: r.CanAutoMergeDependabot, CanAutoRepair: r.CanAutoRepair,
		LookAfterPRs:                    lookAfterJSON(r.LookAfterPrs),
		ShouldArchiveSessionsAfterMerge: r.ShouldArchiveSessionsAfterMerge,
		CanAutoDeleteBranches:           r.CanAutoDeleteBranches, ShouldKeepBranchesCurrent: r.ShouldKeepBranchesCurrent,
		ShouldArchiveSessionsAfterPRClose: r.ShouldArchiveSessionsAfterPrClose, ShouldArchiveIdleSessions: r.ShouldArchiveIdleSessions,
		ShouldCopyEnvFiles:  r.ShouldCopyEnvFiles,
		ShouldStackSameCode: r.ShouldStackSameCode,
		MergeStrategy:       r.MergeStrategy, WorktreeBaseDir: r.WorktreeBaseDir, DefaultSubagentPool: r.DefaultSubagentPool, SetupScript: r.SetupScript, ServeScript: r.ServeScript,
		SentryOrg: r.SentryOrg, HasLinearAPIKey: r.LinearApiKey != "", HasSentryAuthToken: r.SentryApiKey != "",
		TrackerKeyNames: trackerKeyNames(c, r),
	}
	if _, remote := c.(*cloudrpc.RemoteClient); !remote {
		result.IsTrusted = &r.IsTrusted
	}
	return result
}

func secretPresence(value string) string {
	if value != "" {
		return "set"
	}
	return "not set"
}

// defaultSubagentPoolText names a repo's default subagent pool for display; an
// empty default means sessions run their subagents wherever the main agent does.
func defaultSubagentPoolText(pool string) string {
	if pool == "" {
		return "none"
	}
	return pool
}
