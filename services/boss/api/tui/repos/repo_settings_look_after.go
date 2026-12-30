package repos

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// looksAfterPRs reports whether pull requests opened without Bossanova get
// their failing checks and conflicts fixed and a review.
func looksAfterPRs(l *pb.LookAfterPRs) bool {
	return l.GetChoice() == pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL || l.GetChoice() == pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN
}

func lookAfterLabel(l *pb.LookAfterPRs) string {
	label := "Look after pull requests you open without Bossanova"
	switch n := len(l.GetChosenPrNumbers()); {
	case l.GetChoice() == pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN:
		return fmt.Sprintf("%s (only %d chosen)", label, n)
	case l.GetWaitingCount() > 0 && !looksAfterPRs(l):
		return fmt.Sprintf("%s (%d open)", label, l.GetWaitingCount())
	}
	return label
}

// toggleLookAfterPRs turns it on for every pull request of the person, or off.
// What it does for each stays as it was; the first time it fixes and reviews.
func (m RepoSettingsModel) toggleLookAfterPRs() (RepoSettingsModel, tea.Cmd) {
	was := m.repo.GetLookAfterPrs()
	next := &pb.LookAfterPRs{ShouldFix: true, ShouldReview: true}
	if was.GetChoice() != pb.LookAfterChoice_LOOK_AFTER_CHOICE_UNSPECIFIED {
		next = proto.CloneOf(was)
	}
	next.ChosenPrNumbers, next.WaitingCount = nil, 0
	next.Choice = pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL
	if looksAfterPRs(was) {
		next.Choice = pb.LookAfterChoice_LOOK_AFTER_CHOICE_NONE
	}
	m.repo.LookAfterPrs = next
	return m, m.saveSettings(&pb.UpdateRepoRequest{Id: m.repoID, LookAfterPrs: next})
}
