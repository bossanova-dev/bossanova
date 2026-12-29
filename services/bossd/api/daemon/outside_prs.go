package server

import (
	"errors"
	"slices"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

// maxChosenPRs is the most a person can pick out by hand.
const maxChosenPRs = 100

// OutsidePRs looks after pull requests that were opened without Bossanova.
type OutsidePRs interface {
	// Waiting are the person's own open ones that nothing looks after yet.
	Waiting(repoID string) []vcs.PRSummary
	// Wake has the settings read again now.
	Wake()
}

// keepers look after something on their own and are nil until they are set.
type keepers struct {
	outsidePRs OutsidePRs
	planLeft   PlanLeft
	mergeRules MergeRules
}

// SetOutsidePRs is called before the server serves anything.
func (s *Server) SetOutsidePRs(prs OutsidePRs) { s.outsidePRs = prs }

// lookAfterChanged has new settings acted on; nil is an update without any.
func (s *Server) lookAfterChanged(settings *models.LookAfterPRs) {
	if settings != nil && s.outsidePRs != nil {
		s.outsidePRs.Wake()
	}
}

func (s *Server) waitingPRs(repoID string) []*pb.PRSummary {
	if s.outsidePRs == nil {
		return nil
	}
	waiting := s.outsidePRs.Waiting(repoID)
	out := make([]*pb.PRSummary, len(waiting))
	for i, pr := range waiting {
		out[i] = s.prSummaryToProto(ownedPR{pr: pr})
	}
	return out
}

var lookAfterChoices = map[models.LookAfterChoice]pb.LookAfterChoice{
	models.LookAfterUnasked: pb.LookAfterChoice_LOOK_AFTER_CHOICE_UNSPECIFIED,
	models.LookAfterNone:    pb.LookAfterChoice_LOOK_AFTER_CHOICE_NONE,
	models.LookAfterAll:     pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL,
	models.LookAfterChosen:  pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN,
}

func lookAfterToProto(settings models.LookAfterPRs) *pb.LookAfterPRs {
	out := &pb.LookAfterPRs{
		Choice: lookAfterChoices[settings.Choice], ShouldFix: settings.ShouldFix, ShouldReview: settings.ShouldReview,
		ShouldIncludeDrafts: settings.IncludeDrafts, ShouldReviewTeammates: settings.ReviewTeammates,
	}
	for _, number := range settings.Chosen {
		out.ChosenPrNumbers = append(out.ChosenPrNumbers, clampInt32(number))
	}
	return out
}

// lookAfterFromProto returns nil for an update that leaves the settings alone.
func lookAfterFromProto(p *pb.LookAfterPRs) (*models.LookAfterPRs, error) {
	if p == nil {
		return nil, nil
	}
	out := &models.LookAfterPRs{
		ShouldFix: p.GetShouldFix(), ShouldReview: p.GetShouldReview(),
		IncludeDrafts: p.GetShouldIncludeDrafts(), ReviewTeammates: p.GetShouldReviewTeammates(),
	}
	isKnown := false
	for choice, wire := range lookAfterChoices {
		if wire == p.GetChoice() {
			out.Choice, isKnown = choice, true
		}
	}
	switch {
	case !isKnown:
		return nil, errors.New("unknown look_after_prs choice")
	case len(p.GetChosenPrNumbers()) > maxChosenPRs:
		return nil, errors.New("at most 100 pull requests can be chosen")
	case out.Choice == models.LookAfterChosen:
		for _, number := range p.GetChosenPrNumbers() {
			out.Chosen = append(out.Chosen, int(number))
		}
		slices.Sort(out.Chosen)
	}
	return out, nil
}
