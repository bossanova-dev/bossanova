package daemon

import (
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRunDaemonDoctorReportsRetryingSignInWithoutLoginRemedy_DaemonLifecycle_AC303801(t *testing.T) {
	cases := []struct {
		name      string
		resp      *pb.GetAuthStateResponse
		wantLines []string
	}{
		{
			name: "retrying without failure clock",
			resp: &pb.GetAuthStateResponse{
				UpstreamConfigured: true,
				IsRefreshRetrying:  true,
				UpstreamConnected:  false,
				LastRegisteredAt:   daemonDoctorAgo(12 * time.Minute),
			},
			wantLines: []string{
				"daemon auth: retrying sign-in (network) — last successful registration: 12m",
				"(stream connected: false)",
			},
		},
		{
			name: "retrying with failure clock",
			resp: &pb.GetAuthStateResponse{
				UpstreamConfigured: true,
				IsRefreshRetrying:  true,
				UpstreamConnected:  false,
				LastRegisteredAt:   daemonDoctorAgo(30 * time.Minute),
				AuthFailingSince:   daemonDoctorAgo(5 * time.Minute),
			},
			wantLines: []string{
				"daemon auth: retrying sign-in (network) for 5m",
				"last successful registration: 30m",
				"(stream connected: false)",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := newTestGroup()
			deps.newDaemonDoctorAuthEnv(t)
			deps.stubDaemonAuthStateProbe(t, tc.resp, nil)

			got, err := deps.runDaemonDoctorCapturing(t)
			if err != nil {
				t.Fatalf("retrying sign-in must exit healthy, got err=%v:\n%s", err, got)
			}
			for _, want := range tc.wantLines {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
			for _, unwanted := range []string{"FAIL daemon auth", "sign in again", "run 'boss login'", "\nRemediation:"} {
				if strings.Contains(got, unwanted) {
					t.Errorf("retrying sign-in emitted %q:\n%s", unwanted, got)
				}
			}
		})
	}
}

func TestRunDaemonDoctorFailsAuthoritativeRejectionWithLoginRemedy_DaemonLifecycle_AC303801(t *testing.T) {
	deps := newTestGroup()
	deps.newDaemonDoctorAuthEnv(t)
	deps.stubDaemonAuthStateProbe(t, &pb.GetAuthStateResponse{
		UpstreamConfigured: true,
		NeedsLogin:         true,
		ReloginReason:      "refresh_token_rejected",
		IsRefreshRetrying:  false,
	}, nil)

	got, err := deps.runDaemonDoctorCapturing(t)
	if !errors.Is(err, errDaemonDoctorUnhealthy) {
		t.Fatalf("authoritative rejection must be unhealthy, got err=%v:\n%s", err, got)
	}
	for _, want := range []string{
		"FAIL daemon auth:",
		"(reason: refresh_token_rejected)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "retrying sign-in") {
		t.Errorf("authoritative rejection should not claim retrying:\n%s", got)
	}
	remediation := strings.Index(got, "\nRemediation:")
	login := strings.Index(got, "run 'boss login'")
	if remediation < 0 || login < remediation {
		t.Errorf("authoritative rejection must emit login remedy under Remediation:\n%s", got)
	}
}
