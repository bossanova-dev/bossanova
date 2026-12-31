package chatpicker

import (
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// standingNotes say how the session stands to others: the pull request it
// builds on, an older session that changes the same code, and a move between
// computers.
func (m Model) standingNotes() []string {
	notes := make([]string, 0, 3)
	for _, under := range m.session.GetPrStackedOn() {
		if under.GetIsBaseBranch() {
			notes = append(notes, fmt.Sprintf("Builds on #%d (%s), which merges first.", under.GetPrNumber(), under.GetTitle()))
			break
		}
	}
	if note := sameCodeNote(m.session.GetSameCode()); note != "" {
		notes = append(notes, note)
	}
	if note := moveNote(m.session.GetMove()); note != "" {
		notes = append(notes, note)
	}
	for i, note := range notes {
		notes[i] = m.fitProseLine(note)
	}
	return notes
}

func sameCodeNote(same *pb.SameCode) string {
	if same == nil {
		return ""
	}
	other := same.GetOtherTitle()
	if n := same.GetPrNumber(); n != 0 {
		other = fmt.Sprintf("#%d (%s)", n, other)
	}
	switch same.GetState() {
	case pb.SameCodeState_SAME_CODE_STATE_FOUND:
		if same.GetIsReviewed() {
			return fmt.Sprintf("Changes %s, as %s also does. It was reviewed, so it stays here unless you stack it.", same.GetFunctionName(), other)
		}
		return fmt.Sprintf("Changes %s, as %s also does.", same.GetFunctionName(), other)
	case pb.SameCodeState_SAME_CODE_STATE_STACKING:
		return fmt.Sprintf("Both change %s: this will build on %s when its agent pauses.", same.GetFunctionName(), other)
	case pb.SameCodeState_SAME_CODE_STATE_UNSPECIFIED, pb.SameCodeState_SAME_CODE_STATE_STACKED:
	}
	return ""
}

func moveNote(move *pb.SessionMove) string {
	name := move.GetComputerName()
	switch move.GetState() {
	case pb.SessionMoveState_SESSION_MOVE_STATE_MOVING:
		return fmt.Sprintf("Moving to %s. Its agents go on there.", name)
	case pb.SessionMoveState_SESSION_MOVE_STATE_FAILED:
		return fmt.Sprintf("Could not move to %s: %s", name, move.GetError())
	case pb.SessionMoveState_SESSION_MOVE_STATE_ARRIVED:
		return "Came from " + name + "."
	case pb.SessionMoveState_SESSION_MOVE_STATE_GONE:
		return "Now on " + name + "."
	case pb.SessionMoveState_SESSION_MOVE_STATE_UNSPECIFIED:
	}
	return ""
}
