package contentkeys

import (
	"errors"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/rs/zerolog"
)

// ErrNoSealingKey means this device's verified roster entry carries no sealing
// key, so it can neither mint a scope's first key nor receive one.
var ErrNoSealingKey = errors.New("minter has no sealing key on verified roster")

// ScopeStatus is what the last sync learned about one scope.
type ScopeStatus struct {
	Scope Scope
	// Ready means sessions in this scope leave with a sealed body.
	Ready bool
	// Legacy means the scope has never had a key, so plaintext is still allowed.
	Legacy bool
	// Recipients counts the roster devices that can receive this scope's key.
	Recipients int
	Err        error
}

// Status is the outcome of the last sync attempt.
type Status struct {
	// Checked is when the last sync attempt finished; zero before the first.
	Checked time.Time
	Err     error
	Scopes  []ScopeStatus
	// Routing lists the organization and repository lists the sync could not load.
	Routing []RoutingError
}

// ProblemKind names why sessions in a scope leave without their sealed body.
type ProblemKind int

const (
	ProblemSyncFailed ProblemKind = iota + 1
	ProblemUnowned
	ProblemNoSealingKey
	ProblemNoRecipients
	ProblemNotReady
	ProblemAwaitingKey
	ProblemRouting
)

// Problem is one reason content keys are not ready, with what fixes it.
type Problem struct {
	Kind ProblemKind
	// Scope is nil for a failure that stopped the whole sync.
	Scope *Scope
	Err   error
}

// Remedy says what happens next, or the one command that fixes the problem.
func (p Problem) Remedy() string {
	switch p.Kind {
	case ProblemUnowned:
		return "This machine has no signed-in owner. Run 'boss login' on it."
	case ProblemNoSealingKey:
		return "This machine's roster entry has no sealing key. Update boss on this machine and run 'boss daemon restart'."
	case ProblemNoRecipients:
		return "This organization's roster is not founded. bossd founds it automatically on the computer of an organization owner who is its only owner; with several owners, one of them runs 'boss org roster found'."
	case ProblemNotReady:
		return "The organization key is being created or rotated. bossd finishes this automatically once an organization owner's computer is online."
	case ProblemAwaitingKey:
		return "Another of your computers already holds your account key. bossd on any of them that is online shares it with this machine within 5 minutes; nothing to run."
	case ProblemRouting:
		return "bossd keeps using the last list it loaded and retries every 5 minutes; until then, sessions in repositories it cannot place in an organization are sent without their encrypted body. If this persists, run 'boss daemon restart'."
	default:
		return "bossd retries every 5 minutes. If this persists, run 'boss daemon restart'."
	}
}

// Message is the problem as one log or doctor line.
func (p Problem) Message() string {
	what := "content keys unavailable"
	switch p.Kind {
	case ProblemUnowned:
		what = "no registered owner for this machine"
	case ProblemNoSealingKey:
		what = "this machine has no sealing key on its roster"
	case ProblemNoRecipients:
		what = "no device can hold this organization's key"
	case ProblemNotReady:
		what = "organization key not ready"
	case ProblemAwaitingKey:
		what = "waiting for another of your computers to share your account key"
	case ProblemRouting:
		what = "organization list unavailable"
	case ProblemSyncFailed:
		what = "content key sync failed"
	}
	if p.Err != nil {
		what += ": " + p.Err.Error()
	}
	return what
}

// Problems lists every reason the last sync left a scope without a usable key.
func (s Status) Problems() []Problem {
	if s.Checked.IsZero() {
		return nil
	}
	var out []Problem
	scoped := false
	for i := range s.Scopes {
		scope := s.Scopes[i]
		kind := scopeProblemKind(scope)
		// A never-keyed scope is fine while it can still get a key; an organization
		// no device can hold a key for stays keyless, so encrypted egress sends headers only.
		if scope.Ready || scope.Legacy && (kind == ProblemNotReady || kind == ProblemAwaitingKey) {
			continue
		}
		scoped = true
		out = append(out, Problem{Kind: kind, Scope: &s.Scopes[i].Scope, Err: scope.Err})
	}
	for _, r := range s.Routing {
		p := Problem{Kind: ProblemRouting, Err: r.Err}
		if r.OrganizationID != "" {
			p.Scope = &Scope{Kind: contentkey.ScopeOrganization, ID: r.OrganizationID}
		}
		out = append(out, p)
	}
	if s.Err != nil && !scoped {
		kind := ProblemSyncFailed
		if errors.Is(s.Err, ErrUnowned) {
			kind = ProblemUnowned
		}
		out = append(out, Problem{Kind: kind, Err: s.Err})
	}
	return out
}

func scopeProblemKind(scope ScopeStatus) ProblemKind {
	switch {
	case errors.Is(scope.Err, ErrNoSealingKey):
		return ProblemNoSealingKey
	case scope.Err != nil:
		return ProblemSyncFailed
	case scope.Scope.Kind == contentkey.ScopeUser:
		return ProblemAwaitingKey
	case scope.Scope.Kind == contentkey.ScopeOrganization && scope.Recipients == 0:
		return ProblemNoRecipients
	default:
		return ProblemNotReady
	}
}

// Status reports the last sync attempt.
func (m *Manager) Status() Status {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	out := m.status
	out.Scopes = append([]ScopeStatus(nil), m.status.Scopes...)
	out.Routing = append([]RoutingError(nil), m.status.Routing...)
	return out
}

func (m *Manager) recordStatus(scopes []ScopeStatus, routing []RoutingError, err error) {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	m.status = Status{Checked: m.cfg.Now(), Err: err, Scopes: scopes, Routing: routing}
}

func sealingRecipients(roster ScopeRoster) int {
	n := 0
	for _, d := range roster.Devices {
		if len(d.SealingKey) == 32 {
			n++
		}
	}
	return n
}

// maxLoggedProblems bounds the set of distinct problems Run remembers having logged.
const maxLoggedProblems = 64

// problemLog logs each distinct problem once until a sync clears every problem.
type problemLog struct {
	logger zerolog.Logger
	seen   map[string]bool
}

func (l *problemLog) observe(problems []Problem) {
	if len(problems) == 0 {
		if len(l.seen) > 0 {
			l.logger.Info().Msg("content keys ready; sessions are sent with their encrypted body again")
		}
		clear(l.seen)
		return
	}
	if l.seen == nil {
		l.seen = make(map[string]bool)
	}
	for _, p := range problems {
		line := p.Message()
		if p.Scope != nil {
			line = p.Scope.ID + "\x00" + line
		}
		if l.seen[line] {
			continue
		}
		if len(l.seen) >= maxLoggedProblems {
			clear(l.seen)
		}
		l.seen[line] = true
		event := l.logger.Warn().Str("problem", p.Message()).Str("remedy", p.Remedy())
		if p.Scope != nil {
			event = event.Str("scope_id", p.Scope.ID).Str("scope_kind", scopeKindName(p.Scope.Kind))
		}
		event.Msg("content keys unavailable; affected sessions are sent without their encrypted body (details: boss daemon doctor)")
	}
}

func scopeKindName(kind contentkey.ScopeKind) string {
	if kind == contentkey.ScopeUser {
		return "user"
	}
	return "organization"
}
