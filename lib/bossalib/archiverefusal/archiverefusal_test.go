package archiverefusal

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

func TestNewErrorRoundTripsThroughWrapping_Sessions_AC309008(t *testing.T) {
	cause := errors.New("held")
	err := fmt.Errorf("archive session: %w",
		NewError(pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES, "notes.txt", cause))

	hold, sentence, ok := From(err)
	if !ok || hold != pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES {
		t.Fatalf("From = %v %q %v, want the local-files refusal", hold, sentence, ok)
	}
	if want := "Archiving would permanently delete files that are not in git, including notes.txt."; sentence != want {
		t.Errorf("sentence = %q, want %q", sentence, want)
	}
	if !errors.Is(err, cause) {
		t.Error("the refusal no longer matches its cause")
	}
}

func TestFromIgnoresOtherErrors_Sessions_AC309008(t *testing.T) {
	if _, _, ok := From(errors.New("archive session: boom")); ok {
		t.Error("From matched an error that refuses nothing")
	}
}

// A file name reaches a terminal and a one-line dialog, so it carries no control
// characters and keeps its end when it is long.
func TestSentenceMakesTheFileNameSafe_Sessions_AC309008(t *testing.T) {
	got := Sentence(pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES, "a\x1b[2Jb\nc.txt")
	if strings.ContainsAny(got, "\x1b\n") {
		t.Errorf("sentence = %q, want no control characters", got)
	}
	long := strings.Repeat("d/", 100) + "keep-me.txt"
	got = Sentence(pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNCOMMITTED_CHANGES, long)
	if !strings.HasSuffix(got, "keep-me.txt.") || len([]rune(got)) > 160 {
		t.Errorf("sentence = %q, want the end of the path, shortened", got)
	}
}

// Only the two file kinds name a file: the others report a state marker or
// nothing, which would read as a file name.
func TestSentenceNamesAFileOnlyForFiles_Sessions_AC309008(t *testing.T) {
	for _, hold := range []pb.AutoArchiveHold{
		pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNPUSHED_COMMITS,
		pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_WORKTREE_STATE,
		pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_CHECK_FAILED,
	} {
		if got := Sentence(hold, "rebase-merge"); strings.Contains(got, "rebase-merge") {
			t.Errorf("Sentence(%v) = %q, want no name", hold, got)
		}
	}
}

// A removal says what it would delete in the same words as an archive, and a
// repository removal also counts the sessions and names the first.
func TestDescribeRemovals_Sessions_AC309110(t *testing.T) {
	const files = pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES
	session := &pb.ArchiveRefusal{Hold: files, Removal: pb.RefusedRemoval_REFUSED_REMOVAL_SESSION}
	repo := func(count int32, hold pb.AutoArchiveHold) *pb.ArchiveRefusal {
		return &pb.ArchiveRefusal{Hold: hold, Removal: pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY, HeldSessionCount: count}
	}
	for _, tc := range []struct {
		refusal       *pb.ArchiveRefusal
		session, file string
		want          string
	}{
		{session, "", "notes.txt", "Removing the session would permanently delete files that are not in git, including notes.txt."},
		{repo(1, files), "Fix login", "notes.txt", "1 session in this repository has work that could be lost. It is “Fix login”. " +
			"Removing the repository would permanently delete files that are not in git, including notes.txt."},
		{repo(2, files), "a\x1bb", "n.txt", "2 sessions in this repository have work that could be lost. The first is “a?b”. " +
			"Removing the repository would permanently delete files that are not in git, including n.txt."},
		{repo(2, files), "", "", "2 sessions in this repository have work that could be lost. " +
			"Removing the repository would permanently delete files that are not in git."},
		{repo(1, pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_CHECK_FAILED), "", "", "1 session in this repository has work that could be lost. " +
			"Could not check which files removing the repository would permanently delete."},
	} {
		if got := Describe(tc.refusal, tc.session, tc.file); got != tc.want {
			t.Errorf("Describe(%v, %q, %q) = %q, want %q", tc.refusal, tc.session, tc.file, got, tc.want)
		}
	}
}

func TestDetailRoundTripsARemoval_Sessions_AC309112(t *testing.T) {
	want := &pb.ArchiveRefusal{
		Hold:             pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		Removal:          pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY,
		HeldSessionCount: 3,
	}
	err := fmt.Errorf("remove repo: %w", NewRemovalError(want, "Fix login", "notes.txt", errors.New("held")))
	got, sentence, ok := Detail(err)
	if !ok || !proto.Equal(got, want) || sentence != Describe(want, "Fix login", "notes.txt") {
		t.Fatalf("Detail = %v %q %v", got, sentence, ok)
	}
}
