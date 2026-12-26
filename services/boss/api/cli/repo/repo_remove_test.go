package repo

import (
	"context"
	"errors"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// removeRefusingClient refuses a removal until it carries consent.
type removeRefusingClient struct {
	Client
	consents []bool
}

func (c *removeRefusingClient) RemoveRepo(_ context.Context, _ string, shouldDiscardFiles bool) error {
	c.consents = append(c.consents, shouldDiscardFiles)
	if shouldDiscardFiles {
		return nil
	}
	return archiverefusal.NewRemovalError(&pb.ArchiveRefusal{
		Hold:             pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		Removal:          pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY,
		HeldSessionCount: 1,
	}, "Fix login", "notes.txt", errors.New("held"))
}

func TestRepoRemoveSaysHowToConsent_Sessions_AC309114(t *testing.T) {
	const lost = "repository repo-1 not removed. 1 session in this repository has work that could be lost. " +
		"It is “Fix login”. Removing the repository would permanently delete files that are not in git, including notes.txt. "
	for name, tc := range map[string]struct {
		agent, want string
	}{
		"a person": {
			want: lost + "Copy or commit anything you want to keep. " +
				"To delete it and remove the repository, run: boss repo remove repo-1 --discard-files",
		},
		"an agent": {
			agent: "chat-1",
			want: lost + "Commit or copy anything that matters, then run: boss repo remove repo-1. " +
				"Use --discard-files only after the user has agreed to delete what is left.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := &removeRefusingClient{}
			run := func(args ...string) error {
				g := New(func(*cobra.Command) (Client, error) { return client, nil },
					Options{Getenv: func(string) string { return tc.agent }})
				cmd := g.RepoCommand()
				cmd.SilenceErrors, cmd.SilenceUsage = true, true
				cmd.SetArgs(args)
				return cmd.Execute()
			}

			err := run("remove", "repo-1")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			// --json and callers still see the daemon's code.
			if code := connect.CodeOf(err); code != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v, want failed precondition", code)
			}
			if err := run("remove", "repo-1", "--discard-files"); err != nil {
				t.Fatalf("consented removal: %v", err)
			}
			if !slices.Equal(client.consents, []bool{false, true}) {
				t.Fatalf("consent sent = %v, want [false true]", client.consents)
			}
		})
	}
}
