package diagnostics

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type repairDoctorFakeClient struct {
	resp *pb.RepairDoctorResponse
}

func (repairDoctorFakeClient) ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error) {
	return nil, nil
}

func (f repairDoctorFakeClient) RepairDoctor(context.Context) (*pb.RepairDoctorResponse, error) {
	return f.resp, nil
}

func (repairDoctorFakeClient) StartRepairWorkflow(context.Context) (*pb.StartRepairWorkflowResponse, error) {
	return &pb.StartRepairWorkflowResponse{}, nil
}

func runTestRepairDoctor(t *testing.T, resp *pb.RepairDoctorResponse) string {
	t.Helper()
	grp := New(func(*cobra.Command) (Client, error) {
		return repairDoctorFakeClient{resp: resp}, nil
	}, Options{})
	cmd := grp.repairCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("repair doctor: %v", err)
	}
	return out.String()
}

func TestRunRepairDoctor_SealedAndRedactedLogs(t *testing.T) {
	ts := timestamppb.New(time.Date(2026, 12, 14, 1, 2, 3, 0, time.UTC))

	t.Run("unopened_sealed_log_reports_encrypted_not_crash", func(t *testing.T) {
		out := runTestRepairDoctor(t, &pb.RepairDoctorResponse{
			Checks: []*pb.RepairDoctorCheck{{Name: "socket", Ok: true}},
			RecentLogs: []*pb.RepairLogSnapshot{{
				SizeBytes:  512,
				ModifiedAt: ts,
				SealedBody: &pb.SealedBody{
					SealedType: "bossanova.v1.RepairLogSnapshot",
					Ciphertext: []byte("ciphertext"),
				},
			}},
		})
		if strings.Contains(out, "runner crashed") || strings.Contains(out, "empty file") {
			t.Fatalf("unopened sealed log blamed runner crash:\n%s", out)
		}
		if !strings.Contains(out, "512 bytes  (encrypted)") || !strings.Contains(out, "\n       (encrypted)\n") {
			t.Fatalf("output missing encrypted placeholders:\n%s", out)
		}
	})

	t.Run("header_only_redacted_log_reports_encrypted_not_crash", func(t *testing.T) {
		out := runTestRepairDoctor(t, &pb.RepairDoctorResponse{
			Checks: []*pb.RepairDoctorCheck{{Name: "socket", Ok: true}},
			RecentLogs: []*pb.RepairLogSnapshot{{
				SizeBytes:  256,
				ModifiedAt: ts,
			}},
		})
		if strings.Contains(out, "runner crashed") || strings.Contains(out, "empty file") {
			t.Fatalf("header-only log blamed runner crash:\n%s", out)
		}
		if !strings.Contains(out, "256 bytes  (encrypted)") || !strings.Contains(out, "\n       (encrypted)\n") {
			t.Fatalf("output missing encrypted placeholders:\n%s", out)
		}
	})

	t.Run("unsealed_empty_log_still_reports_runner_crash", func(t *testing.T) {
		out := runTestRepairDoctor(t, &pb.RepairDoctorResponse{
			Checks: []*pb.RepairDoctorCheck{{Name: "socket", Ok: true}},
			RecentLogs: []*pb.RepairLogSnapshot{{
				Path:       "/var/log/bossd/repair-empty.log",
				SizeBytes:  0,
				ModifiedAt: ts,
			}},
		})
		if !strings.Contains(out, "0 bytes  /var/log/bossd/repair-empty.log") {
			t.Fatalf("output missing path:\n%s", out)
		}
		if !strings.Contains(out, "(empty file — runner crashed before opening log)") {
			t.Fatalf("empty unsealed log missing runner crash note:\n%s", out)
		}
	})

	t.Run("multi_daemon_unopened_sealed_log_keeps_hostname_prefix", func(t *testing.T) {
		out := runTestRepairDoctor(t, &pb.RepairDoctorResponse{
			Checks: []*pb.RepairDoctorCheck{{Name: "[box-a] socket", Ok: true}},
			RecentLogs: []*pb.RepairLogSnapshot{
				{
					SizeBytes:  512,
					ModifiedAt: ts,
					Hostname:   "box-a",
					SealedBody: &pb.SealedBody{
						SealedType: "bossanova.v1.RepairLogSnapshot",
						Ciphertext: []byte("ciphertext"),
					},
				},
				{
					SizeBytes:  128,
					ModifiedAt: ts,
					Hostname:   "box-b",
				},
				{
					Path:       "[box-c] /var/log/bossd/repair-1.log",
					SizeBytes:  256,
					ModifiedAt: ts,
					HeadLine:   "[runner] spawning claude",
					Hostname:   "box-c",
				},
			},
		})
		if !strings.Contains(out, "512 bytes  [box-a] (encrypted)") {
			t.Fatalf("unopened sealed multi-daemon log lost hostname:\n%s", out)
		}
		if !strings.Contains(out, "128 bytes  [box-b] (encrypted)") {
			t.Fatalf("header-only multi-daemon log lost hostname:\n%s", out)
		}
		if !strings.Contains(out, "256 bytes  [box-c] /var/log/bossd/repair-1.log") || strings.Contains(out, "[box-c] [box-c]") {
			t.Fatalf("already-prefixed multi-daemon log formatted wrong:\n%s", out)
		}
	})
}
