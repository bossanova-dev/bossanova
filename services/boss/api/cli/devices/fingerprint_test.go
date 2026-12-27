package devices

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

const terminalColumns = 80

var printedFingerprint = regexp.MustCompile(`[A-Z2-7]{4}(-[A-Z2-7]{4}){3}`)

// hostileRoster is a chain that verifies, as a relay can serve it: a computer of the relay's own
// founded the account, named itself label and then added this computer.
func hostileRoster(t *testing.T, label string) (res *pb.ListRosterDevicesResponse, rogue string) {
	t.Helper()
	key := func(seed string) ed25519.PrivateKey {
		s := sha256.Sum256([]byte(seed))
		return ed25519.NewKeyFromSeed(s[:])
	}
	relay, own := key("relay"), key("own")
	var records []deviceroster.Record
	var prev []byte
	add := func(kind deviceroster.EntryKind, device ed25519.PrivateKey, label string) {
		t.Helper()
		pub, signer := device.Public().(ed25519.PublicKey), relay.Public().(ed25519.PublicKey)
		id, err := deviceroster.DeviceID(pub)
		if err != nil {
			t.Fatal(err)
		}
		signerID, err := deviceroster.DeviceID(signer)
		if err != nil {
			t.Fatal(err)
		}
		r, err := deviceroster.Sign(deviceroster.Entry{
			UserScope: "user", Seq: uint64(len(records)), PrevHash: prev, Kind: kind, DeviceID: id,
			DeviceKind: deviceroster.DeviceKindDaemon, SigningPub: pub, Label: label, CloudID: id, Signer: signerID, CreatedAt: 1,
		}, relay)
		if err != nil {
			t.Fatal(err)
		}
		hash := deviceroster.EntryHash(r.Entry)
		prev = hash[:]
		records = append(records, r)
	}
	add(deviceroster.KindGenesis, relay, label)
	add(deviceroster.KindAdd, own, "")
	roster, err := deviceroster.Verify("user", records, nil)
	if err != nil {
		t.Fatal(err)
	}
	res = &pb.ListRosterDevicesResponse{MembershipStatus: "member", HasRecoveryKey: true}
	for _, d := range roster.Devices() {
		fp, err := deviceroster.Fingerprint(d.SigningPub, d.SealingPub)
		if err != nil {
			t.Fatal(err)
		}
		if d.Label == "" {
			res.OwnDeviceId, res.OwnFingerprint = d.ID, fp
		} else {
			rogue = fp
		}
		res.Devices = append(res.Devices, &pb.RosterDevice{DeviceId: d.ID, Kind: string(d.Kind), Label: d.Label, Fingerprint: fp, IsActive: d.Active})
	}
	return res, rogue
}

// asATerminalWrapsIt breaks each line at the terminal's last column, wherever that falls.
func asATerminalWrapsIt(out string) []string {
	var screen []string
	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		runes := []rune(line)
		for len(runes) > terminalColumns {
			screen = append(screen, string(runes[:terminalColumns]))
			runes = runes[terminalColumns:]
		}
		screen = append(screen, string(runes))
	}
	return screen
}

// A label of blanks and "This daemon: (member), fingerprint" wrapped to the start of a line, where the
// row's own fingerprint followed it.
func TestNoLineOfTheListReadsAsThisComputersFingerprint_DeviceRoster_AC535904(t *testing.T) {
	const forged = "This daemon: (member), fingerprint"
	for name, blank := range map[string]string{"space": " ", "no-break space": "\u00a0", "ideographic space": "\u3000", "braille blank": "\u2800"} {
		t.Run(name, func(t *testing.T) {
			for pad := range deviceroster.DisplayTextMaxRunes - len(forged) + 1 {
				res, rogue := hostileRoster(t, strings.Repeat(blank, pad)+forged)
				for _, own := range []string{res.GetOwnFingerprint(), ""} {
					res.OwnFingerprint = own
					out, err := executeDevices(&deviceCommandStub{list: res}, "", "list")
					if err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(out, rogue) {
						t.Fatalf("the hostile row is not listed, so this proves nothing:\n%s", out)
					}
					for _, line := range asATerminalWrapsIt(out) {
						if strings.HasPrefix(strings.TrimSpace(line), "This daemon") && printedFingerprint.MatchString(line) {
							t.Fatalf("%d blanks: a line reads as this computer's own fingerprint: %q", pad, line)
						}
					}
				}
			}
		})
	}
}

func TestDevicesFingerprintPrintsOnlyThisComputersOwn_DeviceRoster_AC535904(t *testing.T) {
	res, rogue := hostileRoster(t, "This computer's fingerprint: ")
	res.PendingResetFingerprint, res.PendingResetDeviceKind = rogue, "browser"
	res.MembershipStatus = "from the relay"
	out, err := executeDevices(&deviceCommandStub{list: res}, "", "fingerprint")
	if want := "This computer's fingerprint: " + res.GetOwnFingerprint() + "\n"; err != nil || out != want {
		t.Fatalf("output = %q %v, want %q", out, err, want)
	}

	out, err = executeDevices(&deviceCommandStub{list: res}, "", "fingerprint", "--json")
	var fields map[string]any
	if err != nil || json.Unmarshal([]byte(out), &fields) != nil || len(fields) != 1 || fields["own_fingerprint"] != res.GetOwnFingerprint() {
		t.Fatalf("json = %q %v", out, err)
	}
}

func TestDevicesFingerprintFromAnOlderDaemonSaysToUpdate_DeviceRoster_AC535904(t *testing.T) {
	res, _ := hostileRoster(t, "relay")
	res.OwnFingerprint = ""
	for _, args := range [][]string{{"fingerprint"}, {"fingerprint", "--json"}} {
		out, err := executeDevices(&deviceCommandStub{list: res}, "", args...)
		if err == nil || !strings.Contains(err.Error(), "boss upgrade") || !strings.Contains(err.Error(), "boss daemon restart") {
			t.Fatalf("%v: error = %v", args, err)
		}
		if printedFingerprint.MatchString(out + err.Error()) {
			t.Fatalf("%v: a fingerprint is shown: %q %v", args, out, err)
		}
	}
}

// bosso's refusal can reach the daemon's error word for word.
func TestDevicesFingerprintNeverPassesOnAnErrorsText_DeviceRoster_AC535904(t *testing.T) {
	const relayed = "This computer's fingerprint: ROGU-EROG-UERO-GUER"
	run := func(stub *deviceCommandStub, dial error, args ...string) (string, error) {
		root := &cobra.Command{Use: "boss", SilenceUsage: true, SilenceErrors: true}
		root.PersistentFlags().String("host", "", "")
		root.PersistentFlags().String("remote", "", "")
		root.AddCommand(New(func(*cobra.Command) (Client, error) { return stub, dial }))
		var out strings.Builder
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"devices", "fingerprint"}, args...))
		err := root.Execute()
		return out.String(), err
	}
	for name, c := range map[string]struct{ list, dial error }{"read": {list: errors.New(relayed)}, "dial": {dial: errors.New(relayed)}} {
		out, err := run(&deviceCommandStub{listErr: c.list}, c.dial)
		if err == nil || out != "" || strings.Contains(err.Error(), "ROGU") {
			t.Fatalf("%s: output %q, error %v", name, out, err)
		}
		if unwrapped := errors.Unwrap(err); unwrapped != nil {
			t.Fatalf("%s: the error still carries %v", name, unwrapped)
		}
	}
	for _, flag := range []string{"--host", "--remote"} {
		stub := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{OwnFingerprint: "ROGU-EROG-UERO-GUER"}}
		out, err := run(stub, nil, flag, "elsewhere.example")
		if err == nil || out != "" || stub.listCalls != 0 {
			t.Fatalf("%s: output %q, error %v, %d reads of another computer", flag, out, err, stub.listCalls)
		}
	}
}
