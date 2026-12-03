package daemoncaps

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRepoSetupCommandAuthority(t *testing.T) {
	cmd := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetRepoSetup{GetRepoSetup: &pb.GetRepoSetupCommand{RepoId: "repo-1"}}}
	if access, ok := OrchestratorCommandAccess(cmd); !ok || access != AccessObserve {
		t.Fatalf("access=%v, classified=%v", access, ok)
	}
	if OrchestratorCommandCarriesContent(cmd) {
		t.Fatal("setup metadata must not be content")
	}
	target, ok := OrchestratorCommandTargets(cmd)
	if !ok || target.Machine || target.Fanout || len(target.Fields) != 1 || target.Fields[0] != (CommandTargetField{Field: "repo_id", Kind: "repo"}) {
		t.Fatalf("targets=%+v, classified=%v", target, ok)
	}
}
