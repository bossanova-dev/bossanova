// Package archiverefusal is the answer an archive, or a session or repository
// removal, gets when removing a worktree would permanently delete files that
// exist nowhere else: one sentence, shared by every surface, and a typed error
// detail a client can act on.
package archiverefusal

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// maxFileNameRunes keeps the sentence readable; the end of a path names the file.
const maxFileNameRunes = 80

// Sentence says what archiving would delete. filePath is named when the hold is
// about files; empty leaves the name out, which is how the sentence crosses the
// relay unsealed.
func Sentence(hold pb.AutoArchiveHold, filePath string) string {
	return Describe(&pb.ArchiveRefusal{Hold: hold}, "", filePath)
}

// Describe says what the refused archive or removal would delete. A repository
// removal also says how many sessions hold work, and names one as sessionName.
// Either name may be empty, which is how the sentence crosses the relay
// unsealed.
func Describe(refusal *pb.ArchiveRefusal, sessionName, filePath string) string {
	switch refusal.GetRemoval() {
	case pb.RefusedRemoval_REFUSED_REMOVAL_SESSION:
		return lost("removing the session", refusal.GetHold(), filePath)
	case pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY:
		return held(int(refusal.GetHeldSessionCount()), sessionName) + " " +
			lost("removing the repository", refusal.GetHold(), filePath)
	default:
		return lost("archiving", refusal.GetHold(), filePath)
	}
}

// lost is what action would delete; action starts in lower case.
func lost(action string, hold pb.AutoArchiveHold, filePath string) string {
	start := strings.ToUpper(action[:1]) + action[1:]
	switch hold {
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNCOMMITTED_CHANGES:
		return start + " would permanently delete uncommitted changes" + including(filePath) + "."
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES:
		return start + " would permanently delete files that are not in git" + including(filePath) + "."
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNPUSHED_COMMITS:
		// The branch is kept, so only commits no branch holds are lost.
		return start + " would permanently delete commits that are not on any branch."
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_WORKTREE_STATE:
		return start + " could permanently delete work: the worktree is locked, in the middle of a rebase or merge, or has a submodule."
	default:
		return "Could not check which files " + action + " would permanently delete."
	}
}

// held says how many of a repository's sessions hold work, and names one.
func held(count int, sessionName string) string {
	subject, named := fmt.Sprintf("%d sessions in this repository have work that could be lost.", count), " The first is "
	if count == 1 {
		subject, named = "1 session in this repository has work that could be lost.", " It is "
	}
	if sessionName == "" {
		return subject
	}
	name := []rune(printable(sessionName))
	if len(name) > maxFileNameRunes {
		name = append(name[:maxFileNameRunes-1], '…')
	}
	return subject + named + "“" + string(name) + "”."
}

// printable makes untrusted text safe for a terminal and a one-line dialog.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, text)
}

func including(filePath string) string {
	if filePath == "" {
		return ""
	}
	name := []rune(printable(filePath))
	if len(name) > maxFileNameRunes {
		name = append([]rune{'…'}, name[len(name)-maxFileNameRunes+1:]...)
	}
	return ", including " + string(name)
}

// refusal is the error under the Connect error: its text is the sentence, and it
// still matches the caller's own sentinel.
type refusal struct {
	sentence string
	cause    error
}

func (r refusal) Error() string { return r.sentence }

func (r refusal) Unwrap() error { return r.cause }

// NewError refuses an archive: FailedPrecondition, the sentence as the message
// and an ArchiveRefusal detail. errors.Is(err, cause) holds.
func NewError(hold pb.AutoArchiveHold, filePath string, cause error) *connect.Error {
	return NewRemovalError(&pb.ArchiveRefusal{Hold: hold}, "", filePath, cause)
}

// NewRemovalError is NewError for whatever detail says was refused.
func NewRemovalError(detail *pb.ArchiveRefusal, sessionName, filePath string, cause error) *connect.Error {
	err := connect.NewError(connect.CodeFailedPrecondition,
		refusal{sentence: Describe(detail, sessionName, filePath), cause: cause})
	AddDetail(err, detail)
	return err
}

// AddDetail attaches detail to err.
func AddDetail(err *connect.Error, detail *pb.ArchiveRefusal) {
	// NewErrorDetail fails only when the message cannot marshal, which this
	// one, of enums and a count, always can.
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		err.AddDetail(d)
	}
}

// From reports whether err refuses an archive or a removal for the files it
// would delete, and returns what would be deleted and the sentence to show.
func From(err error) (hold pb.AutoArchiveHold, sentence string, ok bool) {
	detail, sentence, ok := Detail(err)
	return detail.GetHold(), sentence, ok
}

// Detail is From with the whole refusal, for a relay that passes it on.
func Detail(err error) (*pb.ArchiveRefusal, string, bool) {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		return nil, "", false
	}
	for _, detail := range connectErr.Details() {
		value, valueErr := detail.Value()
		if valueErr != nil {
			continue
		}
		if found, isRefusal := value.(*pb.ArchiveRefusal); isRefusal {
			return found, connectErr.Message(), true
		}
	}
	return nil, "", false
}
