package upstream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/daemon/daemonbin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/buildinfo"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog/log"
)

var (
	currentExecutable = os.Executable
	isReleaseBuild    = buildinfo.IsReleaseBuild
)

func rosterUpgradeRemedy() string {
	exe, _ := currentExecutable()
	if daemonbin.IsHomebrewCellarBinary(exe) || isReleaseBuild() {
		return "Run 'brew upgrade bossanova' and 'boss daemon restart'."
	}
	return "Rebuild and restart Bossanova (or run 'brew upgrade bossanova' and 'boss daemon restart' if installed via Homebrew)."
}

// errRosterNotFounded means bosso holds no roster for an organization this
// daemon has never verified one for.
var errRosterNotFounded = errors.New("organization roster is not founded")

// errRosterNotAnchored means no entry from the owner's own devices, and no head
// the owner trusted, vouches for an organization roster bosso relays.
var errRosterNotAnchored = errors.New("organization roster lacks active owner endorsement or trusted anchor")

// OrganizationRosterSigner signs organization roster entries with this daemon's
// roster device key, filling in its own signer and, for a genesis, its own root.
type OrganizationRosterSigner interface {
	SignOrganizationEntry(context.Context, []byte) (org.Record, error)
}

// foundability is whether this daemon may found an organization's roster.
type foundability int

const (
	foundable foundability = iota + 1
	notOwner
	coOwned
)

// foundIfOnlyOwner founds the roster of an unfounded organization when this
// daemon's owner is its only possible founder: the owner of a personal
// organization, or the sole owner of a shared one. A founding another daemon
// wins first is success: the next sync verifies that roster instead.
func (s *OrganizationRosterSync) foundIfOnlyOwner(ctx context.Context, organization *pb.Organization) (foundability, error) {
	scope := s.Owner()
	who, err := s.foundability(ctx, organization, scope.UserID)
	if err != nil || who != foundable {
		return who, err
	}
	if err := s.found(ctx, organization.GetId(), scope); err != nil {
		return who, err
	}
	log.Info().Str("organization_id", organization.GetId()).Msg("founded organization roster with this daemon's owner as its only admin")
	return who, nil
}

func (s *OrganizationRosterSync) foundability(ctx context.Context, organization *pb.Organization, userID string) (foundability, error) {
	if userID == "" || organization.GetCallerRole() != pb.MemberRole_MEMBER_ROLE_OWNER {
		return notOwner, nil
	}
	if organization.GetIsPersonal() && (organization.PersonalUserId == nil || organization.GetPersonalUserId() == userID) {
		return foundable, nil
	}
	if organization.GetMemberCount() == 1 {
		return foundable, nil
	}
	members, err := s.Client.ListOrganizationMembers(ctx, authenticatedRequest(&pb.ListOrganizationMembersRequest{OrganizationId: organization.GetId()}, s.UserToken()))
	if err != nil {
		return 0, fmt.Errorf("list organization owners: %w", err)
	}
	owners := 0
	sole := false
	for _, member := range members.Msg.GetMembers() {
		if member.GetRole() != pb.MemberRole_MEMBER_ROLE_OWNER || member.GetUserId() == "" || member.GetIsInvitePending() {
			continue
		}
		owners++
		sole = member.GetUserId() == userID
	}
	if owners == 1 && sole {
		return foundable, nil
	}
	return coOwned, nil
}

// found appends a locally verified genesis naming this daemon's owner as the
// only admin. bosso accepts a genesis only while the organization has no head,
// so concurrent daemons cannot both found it and a founded roster is never replaced.
func (s *OrganizationRosterSync) found(ctx context.Context, id string, scope deviceroster.Scope) error {
	if s.Signer == nil {
		return errors.New("organization roster signer unavailable")
	}
	raw, err := org.Encode(org.Entry{
		OrganizationID: id,
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: scope.UserID, Role: org.RoleAdmin, RosterRoot: make([]byte, 32)},
		CreatedAt:      uint64(time.Now().Unix()),
		SignerUserID:   scope.UserID,
		SignerDeviceID: "local-device",
	})
	if err != nil {
		return err
	}
	record, err := s.Signer.SignOrganizationEntry(ctx, raw)
	if err != nil {
		return fmt.Errorf("sign organization roster genesis: %w", err)
	}
	own, err := s.OwnerRoster.VerifiedRoster(ctx)
	if err != nil || own == nil || own.UserScope() != scope.UserID {
		return errors.New("verified owner roster unavailable")
	}
	roster, err := org.Verify(id, []org.Record{record}, nil, org.UserRostersFunc(func(user string, root [32]byte) (*device.Roster, error) {
		if user != scope.UserID || own.GenesisHash() != root {
			return nil, org.ErrRosterUnavailable
		}
		return own, nil
	}))
	if err != nil {
		return fmt.Errorf("verify organization roster genesis: %w", err)
	}
	if role, _, active := roster.Role(scope.UserID); !active || role != org.RoleAdmin || len(roster.Members()) != 1 {
		return errors.New("organization roster genesis does not name this owner as its only admin")
	}
	_, err = s.Client.AppendOrganizationRosterEntry(ctx, authenticatedRequest(&pb.AppendOrganizationRosterEntryRequest{OrganizationId: id, Entry: record.Entry, Signature: record.Signature}, s.UserToken()))
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return nil
	}
	if err != nil {
		return fmt.Errorf("publish organization roster genesis: %w", err)
	}
	return nil
}

// recordOrganizationProblem keeps one organization's outcome for Problems and
// logs each distinct problem once instead of on every retry.
func (s *OrganizationRosterSync) recordOrganizationProblem(id string, err error, who foundability) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.problems == nil {
		s.problems = make(map[string]domain.OrganizationRosterProblem)
	}
	previous, had := s.problems[id]
	if err == nil {
		if had {
			log.Info().Str("organization_id", id).Msg("organization roster verified")
		}
		delete(s.problems, id)
		return
	}
	problem := organizationRosterProblem(id, err, who)
	s.problems[id] = problem
	if !had || previous.Message != problem.Message {
		log.Warn().Str("organization_id", id).Str("remedy", problem.Remedy).Msg(problem.Message)
	}
}

func organizationRosterProblem(id string, err error, who foundability) domain.OrganizationRosterProblem {
	out := domain.OrganizationRosterProblem{OrganizationID: id, Message: "organization roster not verified: " + err.Error()}
	switch {
	case errors.Is(err, org.ErrUnknownEntryKind):
		out.Message = "Upgrade Bossanova on this machine: your organization roster uses a newer format"
		out.Remedy = rosterUpgradeRemedy()
	case errors.Is(err, device.ErrUnknownEntryKind):
		out.Message = "Upgrade Bossanova on this machine: your device roster uses a newer format"
		out.Remedy = rosterUpgradeRemedy()
	case errors.Is(err, errRosterNotFounded) && who == notOwner:
		out.Remedy = "An owner of this organization founds its roster: their computer does it automatically when they are its only owner; otherwise one owner runs 'boss org roster found --org " + id + "'."
	case errors.Is(err, errRosterNotFounded) && who == coOwned:
		out.Remedy = "This organization has several owners, so no computer founds its roster on its own. One owner runs 'boss org roster found --org " + id + "'."
	case errors.Is(err, errRosterNotFounded):
		out.Remedy = "bossd founds this roster automatically and retries; if this persists, run 'boss daemon restart'."
	case errors.Is(err, errRosterNotAnchored):
		out.Remedy = "An owner verifies you on the organization's Members page in the web app; then confirm their fingerprint there, or run 'boss org roster trust --org " + id + " --head <hash>' with the head an admin gives you."
	case errors.Is(err, org.ErrRollback), errors.Is(err, org.ErrFork):
		out.Remedy = "bossd keeps the last verified roster and will not accept this one. Compare heads with an admin: 'boss org roster list --org " + id + "'."
	default:
		out.Remedy = "bossd retries automatically; if this persists, run 'boss org roster list --org " + id + "' to see why verification fails."
	}
	return out
}

// Problems lists each organization whose roster is not verified, by ID.
func (s *OrganizationRosterSync) Problems() []domain.OrganizationRosterProblem {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.OrganizationRosterProblem, 0, len(s.problems))
	for _, problem := range s.problems {
		out = append(out, problem)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrganizationID < out[j].OrganizationID })
	return out
}
