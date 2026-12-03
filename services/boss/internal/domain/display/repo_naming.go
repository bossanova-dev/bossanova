package display

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
)

// RepoNameAndBranch derives the defaults shared by repo add and init.
func RepoNameAndBranch(localPath string, validation *pb.ValidateRepoPathResponse) (name, branch string) {
	return vcs.RepoNameAndBranch(localPath, validation.GetOriginUrl(), validation.GetIsGithub(), validation.GetDefaultBranch())
}
