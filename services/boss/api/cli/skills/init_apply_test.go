package skills

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
	"github.com/spf13/cobra"
)

type setupApplyClientFake struct {
	Client
	apply func(context.Context, *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error)
}

func (f *setupApplyClientFake) ApplySetupCheck(ctx context.Context, req *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
	return f.apply(ctx, req)
}

func TestInitApplyOutcomes_BossInit_AC272604(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		outcome pb.SetupCheckApplyOutcome
		line    string
	}{
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_APPLIED, "Applied repo-registered"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK, "repo-registered is already OK"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_WRITTEN_TO_CHECKOUT, "Written to checkout: repo-registered"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_AGENT_TASK, "Not applied: repo-registered is an agent task"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND, "Not applied: run boss init --register"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_NEEDS_HUMAN, "Not applied: repo-registered needs you: boss init --register"},
		{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_BLOCKED, "Not applied: repo-registered is blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.outcome.String(), func(t *testing.T) {
			response := &pb.ApplySetupCheckResponse{Outcome: tc.outcome, Check: &pb.SetupCheck{Id: "repo-registered", Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK}, Fix: &pb.SetupCheckFix{Kind: pb.SetupCheckFixKind_SETUP_CHECK_FIX_KIND_COMMAND, Command: "boss init --register"}, Detail: "test detail"}
			client := &setupApplyClientFake{apply: func(_ context.Context, req *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
				if req.GetCheckId() != "repo-registered" || req.GetWorkspacePath() != dir {
					t.Fatalf("request=%v", req)
				}
				return response, nil
			}}
			g := New(func(*cobra.Command) (Client, error) { return client, nil }, Config{})
			output, err := runInitSubtree(t, g, "", "init", "apply", "repo-registered", "--dir", dir)
			if err != nil {
				t.Fatal(err)
			}
			expected := tc.line + "\n  detail: test detail\n  fix: boss init --register\n  status after: OK\n"
			if output != expected {
				t.Fatalf("output=%q want=%q", output, expected)
			}
			output, err = runInitSubtree(t, g, "", "init", "apply", "repo-registered", "--dir", dir, "--json")
			if err != nil {
				t.Fatal(err)
			}
			data, err := bossmcp.MarshalSetupCheckApply(response)
			if err != nil {
				t.Fatal(err)
			}
			if output != string(data) {
				t.Fatalf("JSON=%q want=%q", output, data)
			}
		})
	}
}

func TestInitApplyErrorsAndUnreachable_BossInit_AC272604(t *testing.T) {
	calls := 0
	client := &setupApplyClientFake{apply: func(context.Context, *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
		calls++
		return nil, syscall.ECONNREFUSED
	}}
	g := New(func(*cobra.Command) (Client, error) { return client, nil }, Config{SetupCheckServiceInstalled: func() bool { return true }})
	if _, err := runInitSubtree(t, g, "", "init", "apply"); err == nil || calls != 0 {
		t.Fatalf("missing argument: %v calls=%d", err, calls)
	}
	output, err := runInitSubtree(t, g, "", "init", "apply", "repo-registered", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"daemon-running", "boss daemon start", "SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND"} {
		if !strings.Contains(output, token) {
			t.Errorf("missing %q in %s", token, output)
		}
	}
	client.apply = func(context.Context, *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
		return nil, errors.New("unknown setup check")
	}
	if _, err := runInitSubtree(t, g, "", "init", "apply", "unknown"); err == nil {
		t.Fatal("unknown check succeeded")
	}
}
