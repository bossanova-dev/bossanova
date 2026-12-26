package freetier

import (
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestMachinesMergesOfflineRegisteredAndConnectedOnes(t *testing.T) {
	t.Parallel()

	got := Machines(
		[]*pb.OrganizationDaemon{{DaemonId: "d-offline", Hostname: "attic"}, {DaemonId: "d-both", Hostname: "desk"}},
		[]*pb.DaemonInfo{{DaemonId: "d-both", Hostname: "desk"}, {DaemonId: "d-other-org", Hostname: "work"}},
	)

	want := []Machine{{ID: "d-offline", Name: "attic"}, {ID: "d-both", Name: "desk"}, {ID: "d-other-org", Name: "work"}}
	if len(got) != len(want) {
		t.Fatalf("Machines = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Machines = %v, want %v", got, want)
		}
	}
}

func TestFindMachine(t *testing.T) {
	t.Parallel()

	machines := []Machine{
		{ID: "d-1", Name: "Attic.local"},
		{ID: "d-2", Name: "desk"},
		{ID: "d-3", Name: "desk"},
	}
	for _, tc := range []struct {
		ref, wantID, wantErr string
	}{
		{ref: "d-3", wantID: "d-3"},
		{ref: "attic.local", wantID: "d-1"},
		{ref: "desk", wantErr: "use an id: desk (d-2), desk (d-3)"},
		{ref: "laptop", wantErr: "your machines are: Attic.local (d-1)"},
		{ref: "", wantErr: "no machine"},
	} {
		got, err := FindMachine(machines, tc.ref)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("FindMachine(%q) error = %v, want it to contain %q", tc.ref, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got.ID != tc.wantID {
			t.Errorf("FindMachine(%q) = %v, %v; want id %s", tc.ref, got, err, tc.wantID)
		}
	}
	if _, err := FindMachine(nil, "desk"); err == nil || !strings.Contains(err.Error(), "no machines") {
		t.Errorf("FindMachine with no machines error = %v", err)
	}
}
