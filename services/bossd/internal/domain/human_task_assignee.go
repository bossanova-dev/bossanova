package domain

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrTeamUnavailable says the organization's members cannot be read now.
	ErrTeamUnavailable = errors.New("the members of the organization cannot be looked up right now")
	// ErrNotTeamMember refuses to hand a task to somebody who would never see it.
	ErrNotTeamMember = errors.New("cannot hand the task over")
)

// TeamMember is a person a human task can be handed to.
type TeamMember struct {
	UserID string
	Name   string
	Email  string
}

// Team is the organization a repository belongs to.
type Team struct {
	// OwnerID is the user this machine belongs to.
	OwnerID string
	Members []TeamMember
	// IsSharing says members see each other's sessions.
	IsSharing bool
}

// Assignee finds the member who names: by user id, email address or full name.
// The machine's owner is the zero TeamMember, whose task it is anyway.
func (t Team) Assignee(who string) (TeamMember, error) {
	who = oneLine(who)
	var found []TeamMember
	for _, m := range t.Members {
		if m.UserID == who || strings.EqualFold(m.Email, who) {
			found = []TeamMember{m}
			break
		}
		if strings.EqualFold(m.Name, who) {
			found = append(found, m)
		}
	}
	switch {
	case len(found) == 1 && found[0].UserID == t.OwnerID:
		return TeamMember{}, nil
	case len(t.Members) < 2:
		return TeamMember{}, fmt.Errorf("%w: this session belongs to no organization with other members", ErrNotTeamMember)
	case len(found) > 1:
		return TeamMember{}, fmt.Errorf("%w: more than one member is called %q; use an email address", ErrNotTeamMember, who)
	case len(found) == 0:
		return TeamMember{}, fmt.Errorf("%w: no member is called %q. The members are %s", ErrNotTeamMember, who, t.names())
	case !t.IsSharing:
		return TeamMember{}, fmt.Errorf("%w: %s cannot see this session. An owner of the organization can let members see each other's sessions in its settings", ErrNotTeamMember, found[0].label())
	}
	return found[0], nil
}

func (t Team) names() string {
	names := make([]string, 0, len(t.Members))
	for _, m := range t.Members {
		names = append(names, m.label())
	}
	return strings.Join(names, ", ")
}

func (m TeamMember) label() string {
	switch {
	case m.Name == "":
		return m.Email
	case m.Email == "":
		return m.Name
	}
	return m.Name + " (" + m.Email + ")"
}

// HumanTaskAssignment hands an open task to Member, or back to the machine's
// owner when Member is zero.
type HumanTaskAssignment struct {
	ID     string
	Member TeamMember
	// AgentSessionID, when set, must be the chat the task belongs to.
	AgentSessionID string
}

// CanAssignHumanTask refuses an agent chat another session's task.
func CanAssignHumanTask(caller *CallerPrincipal, task HumanTask) error {
	if caller != nil && caller.Kind == CallerAgentChat && caller.SessionID != task.SessionID {
		return fmt.Errorf("%w: an agent chat may assign only its own session's tasks", ErrHumanTaskAuthority)
	}
	return nil
}
