package daemon

import (
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRunDaemonDoctorReportsARefusedMachineWithoutFailing(t *testing.T) {
	deps := newTestGroup()

	deps.newDaemonDoctorAuthEnv(t)
	deps.stubDaemonAuthStateProbe(t, &pb.GetAuthStateResponse{
		UpstreamConfigured:  true,
		IsOverDaemonLimit:   true,
		MaxDaemonCount:      1,
		PlaceHolderHostname: "studio-mac",
	}, nil)

	got, err := deps.runDaemonDoctorCapturing(t)

	if err != nil {
		t.Fatalf("a refused machine is not a broken daemon: %v\n%s", err, got)
	}
	want := "daemon auth: signed in, not connected to Cloud. Free covers 1 computer, and studio-mac has the place."
	if !strings.Contains(got, want) {
		t.Errorf("output missing %q:\n%s", want, got)
	}
	if strings.Contains(got, "FAIL daemon auth") {
		t.Errorf("a refused machine failed the auth check:\n%s", got)
	}
}
