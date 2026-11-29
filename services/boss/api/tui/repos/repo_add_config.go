package repos

import (
	"context"
	"slices"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// applyRepoConfig persists the add-form merge-strategy / automation options onto
// a freshly-created repo via UpdateRepo. It returns the updated repo (or the
// original when nothing changed) and any error from the settings write. The repo
// already exists, so callers treat that error as non-fatal.
func applyRepoConfig(ctx context.Context, c AddClient, repo *pb.Repo, snap repoConfigSnapshot) (*pb.Repo, error) {
	req, changed := repoConfigUpdate(repo.GetId(), snap)
	if !changed {
		return repo, nil
	}
	updated, err := c.UpdateRepo(ctx, req)
	if err != nil {
		return repo, err
	}
	return updated, nil
}

// changedBool reports whether cur differs from the creation default def. Wrapping
// the comparison keeps the named default constants readable (a bare `cur != true`
// literal would be folded away by staticcheck) while documenting the WYSIWYG
// "persist only what the user changed" intent.
func changedBool(cur, def bool) bool { return cur != def }

// repoConfigUpdate builds an UpdateRepoRequest for any add-form options that
// differ from the bossd creation defaults. The bool reports whether anything
// needs persisting.
func repoConfigUpdate(repoID string, snap repoConfigSnapshot) (*pb.UpdateRepoRequest, bool) {
	req := &pb.UpdateRepoRequest{Id: repoID}
	changed := false

	if ms := snap.mergeStrategy; ms != "" && ms != defaultRepoMergeStrategy {
		req.MergeStrategy = &ms
		changed = true
	}

	autoMerge := slices.Contains(snap.automation, automationAutoMerge)
	dependabot := slices.Contains(snap.automation, automationDependabot)
	repair := slices.Contains(snap.automation, automationRepair)
	if changedBool(autoMerge, defaultCanAutoMerge) {
		req.CanAutoMerge = &autoMerge
		changed = true
	}
	if changedBool(dependabot, defaultCanAutoMergeDependabot) {
		req.CanAutoMergeDependabot = &dependabot
		changed = true
	}
	if changedBool(repair, defaultCanAutoRepair) {
		req.CanAutoRepair = &repair
		changed = true
	}

	return req, changed
}
