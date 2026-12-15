package home

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func encryptionProblems(n int) *pb.GetEncryptionStatusResponse {
	out := &pb.GetEncryptionStatusResponse{IsAvailable: true}
	for i := range n {
		out.Problems = append(out.Problems, &pb.EncryptionProblem{
			Component: "organization-roster", ScopeKind: "organization", ScopeId: "org-" + string(rune('a'+i)),
			Message: "organization roster not verified: organization roster is not founded",
			Remedy:  "One owner runs 'boss org roster found --org org'.",
		})
	}
	return out
}

func TestEncryptionProblemsShowOnHomeWithRemedy_TerminalEncryption_AC301303(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	c := &credentialReadinessClient{response: &pb.GetAgentCredentialDeviceStatusResponse{}, encryption: encryptionProblems(1)}
	h := Model{Client: c, Ctx: context.Background(), Now: func() time.Time { return now }, Width: 200}
	model, _ := h.Update(h.tickCredentialDeviceReadiness()())
	h = model.(Model)
	line := h.MachineReadinessLine()
	for _, want := range []string{"Encryption isn't ready", "org-a", "boss org roster found"} {
		if !strings.Contains(line, want) {
			t.Fatalf("home warning %q lacks %q", line, want)
		}
	}
	rebuilt := Model{Client: c, Now: h.Now, Width: 200}
	rebuilt.RetainCredentialDeviceReadiness(h)
	if rebuilt.EncryptionLine() == "" {
		t.Fatal("encryption warning lost across a Home rebuild")
	}
}

func TestEncryptionLineQuietWhenReadyOrUnknown(t *testing.T) {
	for name, status := range map[string]*pb.GetEncryptionStatusResponse{
		"unknown":    nil,
		"local-only": {Problems: encryptionProblems(1).Problems},
		"ready":      {IsAvailable: true},
	} {
		if got := (Model{Width: 200, EncryptionStatus: status}).EncryptionLine(); got != "" {
			t.Fatalf("%s: warning %q", name, got)
		}
	}
}

func TestEncryptionLineCapsProblemsAndPointsAtDoctor(t *testing.T) {
	line := (Model{Width: 200, EncryptionStatus: encryptionProblems(5)}).EncryptionLine()
	if strings.Contains(line, "org-d") || !strings.Contains(line, "2 more: run boss daemon doctor") {
		t.Fatalf("warning not capped: %q", line)
	}
}
