package settings

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/auth"
	"github.com/recurser/boss/internal/recoveryflow"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type loginRecoveryClient struct {
	hasKey bool
	set    []byte
}

func (c *loginRecoveryClient) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	return &pb.ListRosterDevicesResponse{MembershipStatus: "member", HasRecoveryKey: c.hasKey}, nil
}

func (c *loginRecoveryClient) SetRecoveryKey(_ context.Context, r *pb.SetRecoveryKeyRequest) error {
	c.set = append([]byte(nil), r.GetPublicKey()...)
	c.hasKey = true
	return nil
}

// answeringReader answers the yes/no question, then types back the last group
// of whatever phrase the command printed.
type answeringReader struct {
	out    *loginVerdictStreams
	answer string
	step   int
}

func (r *answeringReader) Read(p []byte) (int, error) {
	r.step++
	switch r.step {
	case 1:
		return copy(p, r.answer+"\n"), nil
	case 2:
		_, rest, _ := strings.Cut(r.out.stdout.String(), "Recovery phrase:\n")
		phrase, _, _ := strings.Cut(rest, "\n")
		groups := strings.Fields(phrase)
		if len(groups) == 0 {
			return 0, io.EOF
		}
		return copy(p, groups[len(groups)-1]+"\n"), nil
	}
	return 0, io.EOF
}

func loginWithRecovery(t *testing.T, client *loginRecoveryClient, interactive bool, answer string) *loginVerdictStreams {
	t.Helper()
	g := newTestGroup()
	g.options.DaemonAuthSocketPath = func() (string, error) { return "/tmp/bossd.sock", nil }
	g.options.NewRecoveryClient = func(string) recoveryflow.Client { return client }
	g.options.IsInteractive = func(io.Reader) bool { return interactive }
	cmd, out := loginVerdictCmd(t)
	cmd.SetIn(&answeringReader{out: out, answer: answer})
	notify, _, _ := countingNotify()
	verdict := auth.LoginVerification{Outcome: auth.LoginVerified, Email: "person@example.com"}
	if err := g.renderLoginVerdict(cmd, verdict, verdict.Email, notify); err != nil {
		t.Fatalf("login failed: %v", err)
	}
	return out
}

func TestLoginPromptsForRecoveryPhraseAfterGenesis_DeviceRoster_AC301901(t *testing.T) {
	client := &loginRecoveryClient{}
	out := loginWithRecovery(t, client, true, "y")
	if !strings.Contains(out.stdout.String(), "Logged in as person@example.com") {
		t.Fatalf("missing success line: %q", out.String())
	}
	if !strings.Contains(out.stdout.String(), "Set it up now?") || !strings.Contains(out.stdout.String(), "Recovery key set.") {
		t.Fatalf("login did not set up the phrase: %q", out.String())
	}
	if len(client.set) == 0 {
		t.Fatal("no recovery key installed")
	}
	// Once the phrase is set, the next login does not ask again.
	again := loginWithRecovery(t, client, true, "y")
	if strings.Contains(again.String(), "recovery phrase") {
		t.Fatalf("asked again after the phrase was set: %q", again.String())
	}
}

func TestLoginRecoveryPromptSkipsAndReturns_DeviceRoster_AC301901(t *testing.T) {
	client := &loginRecoveryClient{}
	for range 2 {
		out := loginWithRecovery(t, client, true, "n")
		if !strings.Contains(out.stdout.String(), "Set it up now?") || !strings.Contains(out.stdout.String(), recoveryflow.SetupCommand) {
			t.Fatalf("skip did not ask and remind: %q", out.String())
		}
		if len(client.set) != 0 {
			t.Fatal("skipping installed a key")
		}
	}
	quiet := loginWithRecovery(t, client, false, "")
	if !bytes.Contains(quiet.stdout.Bytes(), []byte(recoveryflow.Reminder)) || strings.Contains(quiet.String(), "Set it up now?") {
		t.Fatalf("non-interactive login should only remind: %q", quiet.String())
	}
}
