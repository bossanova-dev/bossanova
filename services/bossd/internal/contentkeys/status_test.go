package contentkeys

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

// runLogged starts Run with a captured logger and returns a stop func.
func runLogged(t *testing.T, m *Manager, buf *bytes.Buffer) func() {
	t.Helper()
	m.cfg.Logger = zerolog.New(buf)
	ctx, cancel := context.WithCancel(t.Context())
	done := safego.Go(zerolog.Nop(), func() { m.Run(ctx) })
	return func() { cancel(); <-done }
}

func TestRunLogsEachDistinctSyncErrorOnce_TerminalEncryption_AC301302(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		r.err = errors.New("roster backend down")
		var buf bytes.Buffer
		stop := runLogged(t, m, &buf)
		synctest.Wait()
		for range 3 {
			time.Sleep(RotationPollInterval)
			synctest.Wait()
		}
		if got := strings.Count(buf.String(), "roster backend down"); got != 1 {
			t.Fatalf("logged a repeated error %d times, want once:\n%s", got, buf.String())
		}
		r.err = errors.New("roster backend timed out")
		m.RequestSync()
		synctest.Wait()
		if !strings.Contains(buf.String(), "roster backend timed out") {
			t.Fatalf("new distinct error not logged:\n%s", buf.String())
		}
		r.err = nil
		m.RequestSync()
		synctest.Wait()
		if !strings.Contains(buf.String(), "content keys ready") {
			t.Fatalf("recovery not logged:\n%s", buf.String())
		}
		r.err = errors.New("roster backend down")
		m.RequestSync()
		synctest.Wait()
		stop()
		if got := strings.Count(buf.String(), "roster backend down"); got != 2 {
			t.Fatalf("error after recovery logged %d times in total, want 2:\n%s", got, buf.String())
		}
	})
}

func TestUnfoundedOrganizationIsReportedWithRemedy_TerminalEncryption_AC301302(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		org := Scope{Kind: contentkey.ScopeOrganization, ID: "org-unfounded"}
		r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: org})
		var buf bytes.Buffer
		stop := runLogged(t, m, &buf)
		synctest.Wait()
		time.Sleep(RotationPollInterval)
		synctest.Wait()
		stop()

		problems := m.Status().Problems()
		if len(problems) != 1 || problems[0].Kind != ProblemNoRecipients || problems[0].Scope == nil || *problems[0].Scope != org {
			t.Fatalf("problems = %+v, want one unfounded-organization problem", problems)
		}
		if !strings.Contains(problems[0].Remedy(), "boss org roster found") {
			t.Fatalf("remedy %q does not name the founding command", problems[0].Remedy())
		}
		if got := strings.Count(buf.String(), "org-unfounded"); got != 1 {
			t.Fatalf("unfounded organization logged %d times, want once:\n%s", got, buf.String())
		}
	})
}

func TestStatusProblems(t *testing.T) {
	user := Scope{Kind: contentkey.ScopeUser, ID: "user"}
	org := Scope{Kind: contentkey.ScopeOrganization, ID: "org"}
	now := time.Unix(1, 0)
	cases := []struct {
		name   string
		status Status
		want   []ProblemKind
	}{
		{"never synced", Status{Err: errors.New("x")}, nil},
		{"all ready", Status{Checked: now, Scopes: []ScopeStatus{{Scope: user, Ready: true}, {Scope: org, Ready: true, Recipients: 1}}}, nil},
		{"never-keyed scope that can still mint", Status{Checked: now, Scopes: []ScopeStatus{{Scope: org, Legacy: true, Recipients: 1}}}, nil},
		{"unowned", Status{Checked: now, Err: ErrUnowned}, []ProblemKind{ProblemUnowned}},
		{"whole sync failed", Status{Checked: now, Err: errors.New("boom")}, []ProblemKind{ProblemSyncFailed}},
		{"no sealing key", Status{Checked: now, Err: ErrNoSealingKey, Scopes: []ScopeStatus{{Scope: org, Recipients: 1, Err: ErrNoSealingKey}}}, []ProblemKind{ProblemNoSealingKey}},
		{"unfounded organization", Status{Checked: now, Scopes: []ScopeStatus{{Scope: org, Legacy: true}}}, []ProblemKind{ProblemNoRecipients}},
		{"rotation pending", Status{Checked: now, Scopes: []ScopeStatus{{Scope: org, Recipients: 2}}}, []ProblemKind{ProblemNotReady}},
		{"user key held elsewhere", Status{Checked: now, Scopes: []ScopeStatus{{Scope: user, Recipients: 2}}}, []ProblemKind{ProblemAwaitingKey}},
		{"never-keyed user scope", Status{Checked: now, Scopes: []ScopeStatus{{Scope: user, Legacy: true, Recipients: 1}}}, nil},
		{"one organization failed beside a ready user scope", Status{Checked: now, Err: errors.New("verify"), Scopes: []ScopeStatus{{Scope: user, Ready: true}, {Scope: org, Err: errors.New("verify")}}}, []ProblemKind{ProblemSyncFailed}},
		{"organization lists unavailable", Status{Checked: now, Scopes: []ScopeStatus{{Scope: user, Ready: true}}, Routing: []RoutingError{{Err: errors.New("down")}, {OrganizationID: "org", Err: errors.New("down")}}}, []ProblemKind{ProblemRouting, ProblemRouting}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []ProblemKind
			for _, p := range tc.status.Problems() {
				got = append(got, p.Kind)
				if p.Remedy() == "" || p.Message() == "" {
					t.Fatalf("problem %+v has no message or remedy", p)
				}
			}
			if len(got) != len(tc.want) {
				t.Fatalf("problems %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("problems %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestSyncRecordsMissingSealingKey(t *testing.T) {
	m, r, _, _ := managerFixture(t)
	r.snapshot.Scopes[0].Devices[0].SealingKey = nil
	if err := m.Sync(t.Context()); !errors.Is(err, ErrNoSealingKey) {
		t.Fatalf("Sync err = %v, want ErrNoSealingKey", err)
	}
	problems := m.Status().Problems()
	if len(problems) != 1 || problems[0].Kind != ProblemNoSealingKey {
		t.Fatalf("problems = %+v, want the missing sealing key", problems)
	}
}
