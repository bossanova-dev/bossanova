package daemon

import (
	"context"
	"fmt"
	"io"

	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// reportDaemonEncryption prints each reason sessions may leave this machine
// without their encrypted body, with its remedy. Only a reported problem fails
// doctor; an unreachable or older daemon is advisory, as the auth check owns that.
func (deps *Group) reportDaemonEncryption(ctx context.Context, out io.Writer, cmd *cobra.Command) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, daemonAuthProbeTimeout)
	defer cancel()
	status, err := deps.probeEncryptionStatus(ctx, cmd)
	if headline, ok := rpcerr.RosterUpgradeHeadline(err); ok {
		_, _ = fmt.Fprintf(out, "encryption: not ready — %s\n", headline)
		_, _ = fmt.Fprintf(out, "  remedy: %s\n", rpcerr.RosterUpgradeRemedy())
		return true
	}
	switch {
	case err != nil && daemonAuthCheckUnsupported(err):
		_, _ = fmt.Fprintln(out, "encryption: unknown — this daemon predates the check; upgrade it and run 'boss daemon restart'")
		return false
	case err != nil:
		_, _ = fmt.Fprintln(out, "encryption: unknown — could not check readiness")
		return false
	case !status.GetIsAvailable():
		_, _ = fmt.Fprintln(out, "encryption: not configured (local-only daemon, or not signed in yet; signing in sets it up by itself)")
		return false
	case len(status.GetProblems()) == 0:
		_, _ = fmt.Fprintln(out, "encryption: ok")
		return false
	}
	_, _ = fmt.Fprintln(out, "encryption: not ready — affected sessions reach the web without their title, branch or review page")
	for _, problem := range status.GetProblems() {
		message, remedy := normalizeEncryptionProblem(problem)
		_, _ = fmt.Fprintf(out, "  %s: %s\n", sanitizeDaemonDoctorLine(encryptionProblemSubject(problem)), sanitizeDaemonDoctorLine(message))
		_, _ = fmt.Fprintf(out, "    remedy: %s\n", sanitizeDaemonDoctorLine(remedy))
	}
	return true
}

func normalizeEncryptionProblem(problem *pb.EncryptionProblem) (message, remedy string) {
	message, remedy = problem.GetMessage(), problem.GetRemedy()
	if headline, ok := rpcerr.RosterUpgradeHeadlineForMessage(message); ok {
		return headline, rpcerr.RosterUpgradeRemedy()
	}
	return message, remedy
}

// encryptionProblemSubject names what a problem is about: "content keys (organization org_1)".
func encryptionProblemSubject(problem *pb.EncryptionProblem) string {
	subject := map[string]string{
		"device-roster":       "device roster",
		"organization-roster": "organization roster",
		"content-keys":        "content keys",
	}[problem.GetComponent()]
	if subject == "" {
		subject = problem.GetComponent()
	}
	if problem.GetScopeId() != "" {
		subject += " (" + problem.GetScopeKind() + " " + problem.GetScopeId() + ")"
	}
	return subject
}

func (deps *Group) probeEncryptionStatus(ctx context.Context, cmd *cobra.Command) (*pb.GetEncryptionStatusResponse, error) {
	if deps.encryptionStatus != nil {
		return deps.encryptionStatus(ctx)
	}
	c, err := deps.newClient(cmd)
	if err != nil {
		return nil, err
	}
	return c.GetEncryptionStatus(ctx)
}
