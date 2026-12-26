package repos

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type AddClient interface {
	ValidateRepoPath(context.Context, string) (*pb.ValidateRepoPathResponse, error)
	DetectSetupScript(context.Context, string) (*pb.DetectSetupScriptResponse, error)
	RegisterRepo(context.Context, *pb.RegisterRepoRequest) (*pb.Repo, error)
	CloneAndRegisterRepo(context.Context, *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error)
	UpdateRepo(context.Context, *pb.UpdateRepoRequest) (*pb.Repo, error)
}
type ListClient interface {
	ListRepos(context.Context) ([]*pb.Repo, error)
	RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error
}
type SettingsClient interface {
	ListRepos(context.Context) ([]*pb.Repo, error)
	UpdateRepo(context.Context, *pb.UpdateRepoRequest) (*pb.Repo, error)
}

// GitHubActions supplies the platform browser and GitHub installation lookup.
type GitHubActions interface {
	OpenURL(string) error
	EnrichInstallURL(context.Context, string, string) string
}

// CommittedConfigPreview is a committed .boss-project.json plan against a
// newly registered repository.
type CommittedConfigPreview struct {
	Found, HasWrites, NeedsConfirmation bool
	Source, Text                        string
}

// CommittedConfigApplier previews and applies a repository's committed
// .boss-project.json after registration.
type CommittedConfigApplier interface {
	PreviewCommitted(ctx context.Context, repo *pb.Repo) (CommittedConfigPreview, error)
	ApplyCommitted(ctx context.Context, repo *pb.Repo, shown CommittedConfigPreview, confirmed bool) (string, error)
}

type LinearLabelClient interface {
	LinearLabelTarget(repo *pb.Repo) bool
	CheckLinearLabels(ctx context.Context, repo *pb.Repo) (LinearLabelGap, error)
	CreateLinearLabels(ctx context.Context, repo *pb.Repo, gap LinearLabelGap) LinearLabelResult
}

type LinearLabelGap struct {
	Workspace, Team, TeamID string
	Missing                 []string
}

type LinearLabelResult struct {
	Created []string
	Failed  []LinearLabelFailure
}

type LinearLabelFailure struct {
	Name, Class string
}

func (m *RepoAddModel) SetGitHubActions(actions GitHubActions)      { m.githubActions = actions }
func (m *RepoAddModel) SetLinearLabels(c LinearLabelClient)         { m.linearLabelClient = c }
func (m *RepoSettingsModel) SetGitHubActions(actions GitHubActions) { m.githubActions = actions }

type SetupClient interface {
	OpenSetupPR(context.Context, string, []string) (*pb.OpenSetupPRResponse, error)
	ListRepos(context.Context) ([]*pb.Repo, error)
	GetRepoSetup(context.Context, string) (*pb.GetRepoSetupResponse, error)
	ListSetupChecks(context.Context, *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error)
	UpdateRepo(context.Context, *pb.UpdateRepoRequest) (*pb.Repo, error)
}

type Client interface {
	AddClient
	ListClient
	SettingsClient
	SetupClient
}
