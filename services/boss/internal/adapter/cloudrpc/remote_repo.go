package cloudrpc

import (
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// remoteSettingsToRepo builds the repository a caller sees from the settings the
// orchestrator serves, which carry no machine-local fields.
func remoteSettingsToRepo(s *pb.RepoSettings) *pb.Repo {
	if s == nil {
		return nil
	}
	repo := &pb.Repo{
		Id:                                s.GetId(),
		DisplayName:                       s.GetDisplayName(),
		MergeStrategy:                     remoteMergeStrategyEnumToString(s.GetMergeStrategy()),
		CanAutoMerge:                      s.GetCanAutoMerge(),
		CanAutoMergeDependabot:            s.GetCanAutoMergeDependabot(),
		CanAutoRepair:                     s.GetCanAutoRepair(),
		ShouldArchiveSessionsAfterMerge:   s.GetShouldArchiveSessionsAfterMerge(),
		ShouldArchiveSessionsAfterPrClose: s.GetShouldArchiveSessionsAfterPrClose(),
		ShouldArchiveIdleSessions:         s.GetShouldArchiveIdleSessions(),
		ShouldCopyEnvFiles:                s.GetShouldCopyEnvFiles(),
		ShouldStackSameCode:               s.ShouldStackSameCode,
		LookAfterPrs:                      s.GetLookAfterPrs(),
		MergeRules:                        s.GetMergeRules(),
		SentryOrg:                         s.GetSentryOrg(),
		DefaultSubagentPool:               s.GetDefaultSubagentPool(),
		UpdatedAt:                         s.GetUpdatedAt(),
	}
	if s.SetupScript != nil {
		repo.SetupScript = s.SetupScript
	}
	return repo
}

func remoteMergeStrategyStringToEnum(s string) pb.MergeStrategy {
	switch strings.ToLower(s) {
	case "rebase":
		return pb.MergeStrategy_MERGE_STRATEGY_REBASE
	case "squash":
		return pb.MergeStrategy_MERGE_STRATEGY_SQUASH
	case "merge":
		return pb.MergeStrategy_MERGE_STRATEGY_MERGE
	default:
		return pb.MergeStrategy_MERGE_STRATEGY_UNSPECIFIED
	}
}

func remoteMergeStrategyEnumToString(ms pb.MergeStrategy) string {
	switch ms {
	case pb.MergeStrategy_MERGE_STRATEGY_REBASE:
		return "rebase"
	case pb.MergeStrategy_MERGE_STRATEGY_SQUASH:
		return "squash"
	case pb.MergeStrategy_MERGE_STRATEGY_MERGE:
		return "merge"
	default:
		return ""
	}
}
