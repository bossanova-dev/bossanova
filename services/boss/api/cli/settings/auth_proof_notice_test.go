package settings

import (
	"strings"
	"testing"

	"github.com/recurser/boss/internal/auth"
	"github.com/recurser/bossalib/kit/config"
)

const wantProofHostingNotice = "Proof pages for your pull requests are stored encrypted on Bossanova for a limited time. You can turn this off in your organization's settings."

func TestLoginProofHostingNotice_RepoSettings_AC279001(t *testing.T) {
	g := newTestGroup()
	cmd, out := loginVerdictCmd(t)
	notify, _, _ := countingNotify()
	verdict := auth.LoginVerification{Outcome: auth.LoginVerified, Email: "dave@example.com"}

	if err := g.renderLoginVerdict(cmd, verdict, verdict.Email, notify); err != nil {
		t.Fatal(err)
	}
	first := out.stdout.String()
	if !strings.Contains(first, wantProofHostingNotice) || strings.Index(first, "Logged in as") > strings.Index(first, wantProofHostingNotice) {
		t.Fatalf("first login output lacks the notice after the success line:\n%s", first)
	}
	saved, err := config.Load()
	if err != nil || saved.ProofHostingNoticeShownAt.IsZero() {
		t.Fatalf("notice not recorded in the boss config: %+v, %v", saved.ProofHostingNoticeShownAt, err)
	}

	out.stdout.Reset()
	if err := g.renderLoginVerdict(cmd, verdict, verdict.Email, notify); err != nil {
		t.Fatal(err)
	}
	if second := out.stdout.String(); strings.Contains(second, "stored encrypted") || !strings.Contains(second, "Logged in as") {
		t.Fatalf("second login output:\n%s", second)
	}
}

func TestLoginProofHostingNotice_SkippedWhenNotVerified(t *testing.T) {
	g := newTestGroup()
	cmd, out := loginVerdictCmd(t)
	notify, _, _ := countingNotify()
	if err := g.renderLoginVerdict(cmd, auth.LoginVerification{Outcome: auth.LoginVerifyInconclusive}, "", notify); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.combined.String(), "stored encrypted") {
		t.Fatalf("inconclusive login printed the notice:\n%s", out.combined.String())
	}
	if saved, err := config.Load(); err != nil || !saved.ProofHostingNoticeShownAt.IsZero() {
		t.Fatalf("inconclusive login recorded the notice: %+v, %v", saved.ProofHostingNoticeShownAt, err)
	}
}
