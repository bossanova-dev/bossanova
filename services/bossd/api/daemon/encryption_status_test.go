package server

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type stubDeviceRosterStatus struct {
	status deviceroster.Status
	err    error
	wait   deviceroster.ApprovalWait
}

func (s stubDeviceRosterStatus) Status() deviceroster.Status             { return s.status }
func (s stubDeviceRosterStatus) SyncError() error                        { return s.err }
func (s stubDeviceRosterStatus) ApprovalWait() deviceroster.ApprovalWait { return s.wait }

type stubOrganizationRosterProblems []domain.OrganizationRosterProblem

func (s stubOrganizationRosterProblems) Problems() []domain.OrganizationRosterProblem { return s }

type stubContentKeyStatus contentkeys.Status

func (s stubContentKeyStatus) Status() contentkeys.Status { return contentkeys.Status(s) }

func TestGetEncryptionStatusLocalOnlyDaemonIsUnavailable(t *testing.T) {
	s := &Server{}
	response, err := s.GetEncryptionStatus(t.Context(), connect.NewRequest(&pb.GetEncryptionStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.IsAvailable || len(response.Msg.Problems) != 0 {
		t.Fatalf("local-only daemon reported %+v", response.Msg)
	}
}

func TestGetEncryptionStatusBeforeSignInIsUnavailableNotFailing(t *testing.T) {
	s := &Server{encryptionStatus: EncryptionStatusSources{
		DeviceRoster: stubDeviceRosterStatus{status: deviceroster.Status{State: deviceroster.Unverified}, err: fmt.Errorf("sync: %w", deviceroster.ErrNoOwner)},
		ContentKeys:  stubContentKeyStatus{Err: errors.New("content key owner unavailable: registered roster owner identity unavailable")},
	}}
	response, err := s.GetEncryptionStatus(t.Context(), connect.NewRequest(&pb.GetEncryptionStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.IsAvailable || len(response.Msg.Problems) != 0 {
		t.Fatalf("fresh install before sign-in reported %+v", response.Msg)
	}
}

func TestGetEncryptionStatusReportsEveryComponentWithRemedy_TerminalEncryption_AC301303(t *testing.T) {
	checked := time.Unix(1_800_000_000, 0)
	s := &Server{encryptionStatus: EncryptionStatusSources{
		DeviceRoster: stubDeviceRosterStatus{status: deviceroster.Status{State: deviceroster.Unverified}, err: errors.New("roster head mismatch")},
		OrganizationRoster: stubOrganizationRosterProblems{{
			OrganizationID: "org-1", Message: "organization roster not verified: organization roster is not founded", Remedy: "One owner runs 'boss org roster found --org org-1'.",
		}},
		ContentKeys: stubContentKeyStatus{Checked: checked, Scopes: []contentkeys.ScopeStatus{
			{Scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-1"}, Legacy: true},
		}},
	}}
	response, err := s.GetEncryptionStatus(t.Context(), connect.NewRequest(&pb.GetEncryptionStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	msg := response.Msg
	if !msg.IsAvailable || msg.DeviceRosterState != deviceroster.Unverified || !msg.ContentKeysCheckedAt.AsTime().Equal(checked) {
		t.Fatalf("status = %+v", msg)
	}
	got := map[string]*pb.EncryptionProblem{}
	for _, p := range msg.Problems {
		if p.Remedy == "" || p.Message == "" {
			t.Fatalf("problem without message or remedy: %+v", p)
		}
		got[p.Component] = p
	}
	if p := got["device-roster"]; p == nil || !strings.Contains(p.Message, "roster head mismatch") {
		t.Fatalf("device roster problem = %+v", p)
	}
	if p := got["organization-roster"]; p == nil || p.ScopeId != "org-1" || p.ScopeKind != "organization" || !strings.Contains(p.Remedy, "boss org roster found") {
		t.Fatalf("organization roster problem = %+v", p)
	}
	if p := got["content-keys"]; p == nil || p.ScopeId != "org-1" || p.ScopeKind != "organization" {
		t.Fatalf("content key problem = %+v", p)
	}
}

func TestDeviceRosterProblemRemedies(t *testing.T) {
	notMember := deviceroster.Status{State: deviceroster.NotMember}
	cases := []struct {
		status  deviceroster.Status
		wait    deviceroster.ApprovalWait
		err     error
		message string
		remedy  string
	}{
		{deviceroster.Status{State: deviceroster.Member}, deviceroster.ApprovalWait{}, errors.New("stale"), "", ""},
		{deviceroster.Status{State: deviceroster.Unverified}, deviceroster.ApprovalWait{}, nil, "", ""},
		{deviceroster.Status{State: deviceroster.Unverified}, deviceroster.ApprovalWait{}, fmt.Errorf("sync: %w", deviceroster.ErrNoOwner), "", "boss login"},
		{notMember, deviceroster.ApprovalWait{}, nil, "not on its owner's device roster", "Approve this machine in Devices"},
		{notMember, deviceroster.ApprovalWait{State: deviceroster.ApprovalWaiting, Code: "123456"}, nil, "waiting for approval from another device, code 123456", "Approve this machine in Devices"},
		{notMember, deviceroster.ApprovalWait{State: deviceroster.ApprovalDeclined}, nil, "declined", "boss devices request"},
		{notMember, deviceroster.ApprovalWait{State: deviceroster.ApprovalRevoked}, nil, "cannot rejoin", "still on the roster"},
		{deviceroster.Status{State: deviceroster.Unverified}, deviceroster.ApprovalWait{}, errors.New("boom"), "", "boss daemon restart"},
	}
	for _, tc := range cases {
		problem := deviceRosterProblem(tc.status, tc.wait, tc.err)
		if tc.remedy == "" {
			if problem != nil {
				t.Fatalf("%+v/%v reported %+v", tc.status, tc.err, problem)
			}
			continue
		}
		if problem == nil || !strings.Contains(problem.Remedy, tc.remedy) || !strings.Contains(problem.Message, tc.message) {
			t.Fatalf("%+v/%+v/%v reported %+v, want message %q and remedy %q", tc.status, tc.wait, tc.err, problem, tc.message, tc.remedy)
		}
	}
}

func TestGetEncryptionStatusReportsEachFailingOrganizationBesideAReadyUserScope_TerminalEncryption_AC301801(t *testing.T) {
	s := &Server{encryptionStatus: EncryptionStatusSources{
		DeviceRoster: stubDeviceRosterStatus{status: deviceroster.Status{State: deviceroster.Member}},
		ContentKeys: stubContentKeyStatus{
			Checked: time.Unix(1_800_000_000, 0),
			Err:     errors.New("sync content keys for org-broken: verify organization roster: down"),
			Scopes: []contentkeys.ScopeStatus{
				{Scope: contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user"}, Ready: true, Recipients: 1},
				{Scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-broken"}, Err: errors.New("verify organization roster: down")},
			},
			Routing: []contentkeys.RoutingError{{OrganizationID: "org-unlisted", Err: errors.New("list repositories: down")}},
		},
	}}
	response, err := s.GetEncryptionStatus(t.Context(), connect.NewRequest(&pb.GetEncryptionStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*pb.EncryptionProblem{}
	for _, p := range response.Msg.Problems {
		if p.Component != "content-keys" || p.ScopeKind != "organization" || p.Remedy == "" {
			t.Fatalf("problem %+v is not one organization's content-key failure", p)
		}
		got[p.ScopeId] = p
	}
	if len(got) != 2 || !strings.Contains(got["org-broken"].GetMessage(), "verify organization roster") || !strings.Contains(got["org-unlisted"].GetMessage(), "list repositories") {
		t.Fatalf("problems = %+v, want one per failing organization and none for the user scope", response.Msg.Problems)
	}
}
