package proof

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type hostingOrchestrator struct {
	orgs    []*pb.Organization
	hosting *pb.OrganizationProofHosting
	isOwner bool
	asked   []string
	writes  []bool
	listErr error
}

func (f *hostingOrchestrator) ListOrganizations(context.Context) ([]*pb.Organization, error) {
	return f.orgs, f.listErr
}

func (f *hostingOrchestrator) GetOrganizationProofHosting(_ context.Context, organizationID string) (*pb.OrganizationProofHosting, error) {
	f.asked = append(f.asked, organizationID)
	return f.hosting, nil
}

func (f *hostingOrchestrator) SetOrganizationProofHosting(_ context.Context, organizationID string, isEnabled bool) (*pb.OrganizationProofHosting, error) {
	f.asked = append(f.asked, organizationID)
	if !f.isOwner {
		return nil, errors.New("permission_denied: only an organization owner can change proof hosting")
	}
	f.writes = append(f.writes, isEnabled)
	f.hosting = &pb.OrganizationProofHosting{IsEnabled: isEnabled, IsLinkSharingEnabled: f.hosting.GetIsLinkSharingEnabled()}
	if !isEnabled {
		f.hosting.DisabledAt = timestamppb.New(time.Date(2026, 11, 27, 1, 2, 3, 0, time.UTC))
		f.hosting.DisabledByUserId = "user-owner"
	}
	return f.hosting, nil
}

func runProof(t *testing.T, g *Group, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "proof", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(g.Commands()...)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func hostingGroup(fake *hostingOrchestrator) *Group {
	return New(Options{HostingClient: func(*cobra.Command) (HostingClient, error) { return fake, nil }})
}

func TestProofHosting_Organizations_AC279001(t *testing.T) {
	t.Run("status reports on and members-only viewing for the only organization", func(t *testing.T) {
		fake := &hostingOrchestrator{orgs: []*pb.Organization{{Id: "org-1"}}, hosting: &pb.OrganizationProofHosting{IsEnabled: true}}
		out, _, err := runProof(t, hostingGroup(fake), "hosting", "status")
		if err != nil {
			t.Fatal(err)
		}
		if out != "Proof hosting: on\nWho can view: organization members\n" || fake.asked[0] != "org-1" {
			t.Fatalf("out = %q, asked %v", out, fake.asked)
		}
	})
	t.Run("an owner turns hosting off and on for --org", func(t *testing.T) {
		fake := &hostingOrchestrator{isOwner: true, hosting: &pb.OrganizationProofHosting{IsEnabled: true, IsLinkSharingEnabled: true}}
		out, _, err := runProof(t, hostingGroup(fake), "hosting", "off", "--org", "org-2")
		if err != nil {
			t.Fatal(err)
		}
		want := "Proof hosting: off (turned off by user user-owner at 2026-11-27T01:02:03Z)\nWho can view: anyone with the link\n"
		if out != want || fake.asked[0] != "org-2" {
			t.Fatalf("off: out = %q, asked %v", out, fake.asked)
		}
		out, _, err = runProof(t, hostingGroup(fake), "hosting", "on", "--org", "org-2")
		if err != nil || !strings.HasPrefix(out, "Proof hosting: on\n") {
			t.Fatalf("on: out = %q, err %v", out, err)
		}
		if len(fake.writes) != 2 || fake.writes[0] || !fake.writes[1] {
			t.Fatalf("writes = %v, want off then on", fake.writes)
		}
	})
	t.Run("a member's write prints the server's refusal", func(t *testing.T) {
		fake := &hostingOrchestrator{hosting: &pb.OrganizationProofHosting{IsEnabled: true}}
		_, _, err := runProof(t, hostingGroup(fake), "hosting", "off", "--org", "org-1")
		if err == nil || !strings.Contains(err.Error(), "only an organization owner") || len(fake.writes) != 0 {
			t.Fatalf("err = %v, writes %v", err, fake.writes)
		}
	})
	t.Run("several organizations need --org", func(t *testing.T) {
		fake := &hostingOrchestrator{orgs: []*pb.Organization{{Id: "org-1"}, {Id: "org-2"}}}
		_, _, err := runProof(t, hostingGroup(fake), "hosting", "status")
		if err == nil || !strings.Contains(err.Error(), "--org") || len(fake.asked) != 0 {
			t.Fatalf("err = %v, asked %v", err, fake.asked)
		}
	})
}
