package diagnostics

import (
	"context"
	"fmt"
	"strings"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

const encryptedRepairLogLabel = "(encrypted)"

func repairLogDisplay(l *pb.RepairLogSnapshot) (path, head string) {
	path = l.GetPath()
	head = l.GetHeadLine()
	if l.GetSealedBody() != nil || path == "" {
		if path == "" {
			path = encryptedRepairLogLabel
		}
		if head == "" {
			head = encryptedRepairLogLabel
		}
	} else if head == "" {
		head = "(empty file — runner crashed before opening log)"
	}
	if h := l.GetHostname(); h != "" {
		prefix := "[" + h + "] "
		if !strings.HasPrefix(path, prefix) {
			path = prefix + path
		}
	}
	return path, head
}

// runRepairDoctor calls the daemon's RepairDoctor RPC and renders the
// returned checklist plus the recent-logs table. The point is to give
// the operator one command that answers "is auto-repair healthy?" without
// needing to grep daemon stderr.
func (deps *Group) runRepairDoctor(cmd *cobra.Command) error {
	c, err := deps.newClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	telemetryClient := deps.commandTelemetryClient(cmd)
	deps.captureRepairStarted(ctx, telemetryClient)
	resp, err := c.RepairDoctor(ctx)
	if err != nil {
		deps.captureRepairCompleted(ctx, telemetryClient, "error")
		return fmt.Errorf("RepairDoctor: %w", err)
	}

	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintln(out, "Auto-repair health check")
	_, _ = fmt.Fprintln(out, "------------------------")
	allOK := true
	for i, ck := range resp.GetChecks() {
		marker := "✓"
		if !ck.GetOk() {
			marker = "✗"
			allOK = false
		}
		_, _ = fmt.Fprintf(out, "  %d. %s %s\n", i+1, marker, ck.GetName())
		if d := ck.GetDetail(); d != "" {
			_, _ = fmt.Fprintf(out, "       %s\n", d)
		}
	}

	logs := resp.GetRecentLogs()
	if len(logs) > 0 {
		_, _ = fmt.Fprintln(out)
		_, _ = fmt.Fprintln(out, "Recent repair logs (newest first):")
		for _, l := range logs {
			path, head := repairLogDisplay(l)
			ts := ""
			if t := l.GetModifiedAt(); t != nil {
				ts = t.AsTime().Local().Format(time.RFC3339)
			}
			_, _ = fmt.Fprintf(out, "  %s  %6d bytes  %s\n", ts, l.GetSizeBytes(), path)
			_, _ = fmt.Fprintf(out, "       %s\n", head)
		}
	}

	_, _ = fmt.Fprintln(out)
	if allOK {
		_, _ = fmt.Fprintln(out, "All checks passed.")
		deps.captureRepairCompleted(ctx, telemetryClient, "success")
		return nil
	}
	_, _ = fmt.Fprintln(out, "One or more checks failed — see details above.")
	deps.captureRepairCompleted(ctx, telemetryClient, "error")
	return fmt.Errorf("repair doctor reported failures")
}
