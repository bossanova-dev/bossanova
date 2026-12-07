package devices

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"strings"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func (s *deviceCommandStub) SetRecoveryKey(_ context.Context, r *pb.SetRecoveryKeyRequest) error {
	s.recoveryKey = append([]byte(nil), r.PublicKey...)
	return s.recoveryErr
}
func (s *deviceCommandStub) PrepareRecoveryAdd(context.Context, *pb.PrepareRecoveryAddRequest) (*pb.PrepareRecoveryAddResponse, error) {
	s.prepares++
	return &pb.PrepareRecoveryAddResponse{Entry: s.recoveryEntry}, nil
}
func (s *deviceCommandStub) SubmitRecoveryAdd(_ context.Context, r *pb.SubmitRecoveryAddRequest) error {
	s.recoverySubmit = r
	return nil
}

type recoveryConfirmationReader struct {
	out   *bytes.Buffer
	wrong bool
	done  bool
}

func (r *recoveryConfirmationReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	phrase := recoveryPrintedPhrase(r.out.String())
	groups := strings.Fields(phrase)
	if len(groups) == 0 {
		return 0, io.EOF
	}
	group := groups[len(groups)-1]
	if r.wrong {
		group = "wrong"
	}
	return copy(p, group+"\n"), nil
}
func recoveryPrintedPhrase(output string) string {
	_, rest, ok := strings.Cut(output, "Recovery phrase:\n")
	if !ok {
		return ""
	}
	phrase, _, _ := strings.Cut(rest, "\n")
	return phrase
}
func TestRecoverySetupPrivateKeyNeverLeavesCLI_DeviceRoster_AC285503(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		s := &deviceCommandStub{}
		cmd := New(func(*cobra.Command) (Client, error) { return s, nil })
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(&recoveryConfirmationReader{out: &out, wrong: wrong})
		cmd.SetArgs([]string{"recovery", "setup"})
		err := cmd.Execute()
		if wrong {
			if err == nil || len(s.recoveryKey) != 0 {
				t.Fatal("unconfirmed recovery key sent")
			}
			continue
		}
		if err != nil {
			t.Fatal("recovery setup failed", err)
		}
		phrase := recoveryPrintedPhrase(out.String())
		seed, err := core.DecodeRecoveryPhrase(phrase)
		if err != nil {
			t.Fatal("setup did not show a valid phrase")
		}
		defer clear(seed)
		key := ed25519.NewKeyFromSeed(seed)
		defer clear(key)
		if !bytes.Equal(s.recoveryKey, key.Public().(ed25519.PublicKey)) || bytes.Equal(s.recoveryKey, seed) {
			t.Fatal("RPC did not receive only recovery public key")
		}
		if strings.Count(out.String(), phrase) != 1 {
			t.Fatal("phrase displayed more than once")
		}
	}
}
func TestRecoverySetupFailurePreservesPhraseAndExplainsUnknownOutcome(t *testing.T) {
	failure := errors.New("roster synchronization failed")
	s := &deviceCommandStub{recoveryErr: failure}
	cmd := New(func(*cobra.Command) (Client, error) { return s, nil })
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(&recoveryConfirmationReader{out: &out})
	cmd.SetArgs([]string{"recovery", "setup"})
	err := cmd.Execute()
	if !errors.Is(err, failure) {
		t.Fatal("setup did not retain the underlying failure")
	}
	if len(s.recoveryKey) != ed25519.PublicKeySize {
		t.Fatal("setup did not attempt the public-key RPC")
	}
	for _, hint := range []string{"may have changed", "both", "boss devices recovery verify"} {
		if !strings.Contains(err.Error(), hint) {
			t.Fatalf("setup error does not explain the uncertain outcome: missing %q", hint)
		}
	}
	phrase := recoveryPrintedPhrase(out.String())
	if phrase == "" || strings.Count(out.String(), phrase) != 1 || strings.Contains(err.Error(), phrase) {
		t.Fatal("failure did not preserve one private phrase display")
	}
}
func TestRecoveryPrivateKeyNeverLeavesCLI_DeviceRoster_AC285501_AC285503(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, 32))
	defer clear(key)
	own := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, 32))
	defer clear(own)
	ownPub := own.Public().(ed25519.PublicKey)
	id, _ := core.DeviceID(ownPub)
	entry, err := core.Encode(core.Entry{UserScope: "user", Seq: 3, PrevHash: make([]byte, 32), Kind: core.KindAdd, DeviceID: id, DeviceKind: core.DeviceKindDaemon, SigningPub: ownPub, CloudID: "daemon", Signer: core.RecoverySigner, CreatedAt: 123})
	if err != nil {
		t.Fatal(err)
	}
	phrase, _ := core.EncodeRecoveryPhrase(key.Seed())
	s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{OwnDeviceId: id, MembershipStatus: "not-member", HasRecoveryKey: true, RecoveryPublicKey: key.Public().(ed25519.PublicKey)}, recoveryEntry: entry}
	out, err := executeDevices(s, phrase+"\n", "recover")
	if err != nil {
		t.Fatal("recover failed", err)
	}
	if s.recoverySubmit == nil || !bytes.Equal(s.recoverySubmit.Entry, entry) || !ed25519.Verify(key.Public().(ed25519.PublicKey), s.recoverySubmit.Entry, s.recoverySubmit.Signature) {
		t.Fatal("CLI did not sign the prepared add")
	}
	if strings.Contains(out, phrase) || bytes.Contains(s.recoverySubmit.Entry, key.Seed()) {
		t.Fatal("private material left CLI")
	}
	s.prepares = 0
	s.recoverySubmit = nil
	_, err = executeDevices(s, "typo\n", "recover")
	if err == nil || s.prepares != 0 || s.recoverySubmit != nil {
		t.Fatal("malformed phrase reached recovery RPC")
	}
}
func TestRecoveryVerifyRotation_DeviceRoster_AC285502(t *testing.T) {
	old := bytes.Repeat([]byte{5}, 32)
	replacement := bytes.Repeat([]byte{6}, 32)
	key := ed25519.NewKeyFromSeed(replacement)
	defer clear(key)
	for _, seed := range [][]byte{old, replacement} {
		phrase, _ := core.EncodeRecoveryPhrase(seed)
		s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{HasRecoveryKey: true, RecoveryPublicKey: key.Public().(ed25519.PublicKey)}}
		out, err := executeDevices(s, phrase+"\n", "recovery", "verify")
		if (err == nil) != bytes.Equal(seed, replacement) {
			t.Fatal("rotation verification mismatch")
		}
		if strings.Contains(out, phrase) || s.recoverySubmit != nil || len(s.recoveryKey) != 0 {
			t.Fatal("verify leaked phrase or changed state")
		}
	}
}

func TestRecoveryList_DeviceRoster_AC285505(t *testing.T) {
	for _, hasKey := range []bool{false, true} {
		s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{HasRecoveryKey: hasKey}}
		out, err := executeDevices(s, "", "list")
		if err != nil || strings.Contains(out, "boss devices recovery setup") == hasKey {
			t.Fatal("recovery nudge does not match key state")
		}
		out, err = executeDevices(s, "", "list", "--json")
		if err != nil || strings.Contains(out, "boss devices recovery setup") {
			t.Fatal("nudge leaked into JSON")
		}
	}
}
