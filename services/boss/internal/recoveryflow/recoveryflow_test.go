package recoveryflow

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type recoveryOfferFake struct {
	roster  *pb.ListRosterDevicesResponse
	listErr error
	setErr  error
	set     []byte
	lists   int
}

func (f *recoveryOfferFake) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	f.lists++
	return f.roster, f.listErr
}

func (f *recoveryOfferFake) SetRecoveryKey(_ context.Context, r *pb.SetRecoveryKeyRequest) error {
	f.set = append([]byte(nil), r.GetPublicKey()...)
	return f.setErr
}

// scriptedReader answers the yes/no question with answer and confirms the
// printed phrase's last group, or wrong when confirm is false.
func scriptedReader(out *bytes.Buffer, answer string, confirm bool) Reader {
	return func(prompt string, hidden bool) ([]byte, error) {
		out.WriteString(prompt)
		if !hidden {
			return []byte(answer), nil
		}
		if !confirm {
			return []byte("wrong"), nil
		}
		groups := strings.Fields(printedPhrase(out.String()))
		return []byte(groups[len(groups)-1]), nil
	}
}

func printedPhrase(output string) string {
	_, rest, _ := strings.Cut(output, "Recovery phrase:\n")
	phrase, _, _ := strings.Cut(rest, "\n")
	return phrase
}

func TestNeeded(t *testing.T) {
	cases := []struct {
		name   string
		roster *pb.ListRosterDevicesResponse
		want   bool
	}{
		{"no roster", nil, false},
		{"member without key", &pb.ListRosterDevicesResponse{MembershipStatus: "member"}, true},
		{"member with key", &pb.ListRosterDevicesResponse{MembershipStatus: "member", HasRecoveryKey: true}, false},
		{"not a member", &pb.ListRosterDevicesResponse{MembershipStatus: "not-member"}, false},
		{"unverified", &pb.ListRosterDevicesResponse{MembershipStatus: "unverified"}, false},
	}
	for _, c := range cases {
		if got := Needed(c.roster); got != c.want {
			t.Errorf("%s: Needed = %t, want %t", c.name, got, c.want)
		}
	}
}

func TestOfferSetsUpPhraseAfterGenesis_DeviceRoster_AC301901(t *testing.T) {
	for _, answer := range []string{"", "y", "YES"} {
		client := &recoveryOfferFake{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
		var out bytes.Buffer
		if err := Offer(context.Background(), &out, scriptedReader(&out, answer, true), true, client); err != nil {
			t.Fatalf("answer %q: %v", answer, err)
		}
		seed, err := core.DecodeRecoveryPhrase(printedPhrase(out.String()))
		if err != nil {
			t.Fatalf("answer %q: printed phrase does not decode: %v", answer, err)
		}
		want := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
		if !bytes.Equal(client.set, want) {
			t.Fatalf("answer %q: installed key does not match the shown phrase", answer)
		}
		if !strings.Contains(out.String(), "Recovery key set.") {
			t.Fatalf("answer %q: no success line in %q", answer, out.String())
		}
	}
}

func TestOfferSkipRemindsAndAsksAgain_DeviceRoster_AC301901(t *testing.T) {
	client := &recoveryOfferFake{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
	for range 2 {
		var out bytes.Buffer
		if err := Offer(context.Background(), &out, scriptedReader(&out, "n", true), true, client); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "Set it up now?") || !strings.Contains(out.String(), SetupCommand) {
			t.Fatalf("skip did not ask and remind: %q", out.String())
		}
		if strings.Contains(out.String(), "Recovery phrase:") || client.set != nil {
			t.Fatal("skipping showed or installed a phrase")
		}
	}
}

func TestOfferHiddenWhenNotNeeded_DeviceRoster_AC301901(t *testing.T) {
	for name, client := range map[string]*recoveryOfferFake{
		"key set":     {roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member", HasRecoveryKey: true}},
		"not member":  {roster: &pb.ListRosterDevicesResponse{MembershipStatus: "not-member"}},
		"unreachable": {listErr: errors.New("daemon down")},
	} {
		var out bytes.Buffer
		read := func(string, bool) ([]byte, error) {
			t.Fatalf("%s: prompt asked a question", name)
			return nil, nil
		}
		if err := Offer(context.Background(), &out, read, true, client); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Len() != 0 {
			t.Fatalf("%s: printed %q", name, out.String())
		}
	}
}

func TestOfferNonInteractiveOnlyReminds(t *testing.T) {
	client := &recoveryOfferFake{roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}}
	var out bytes.Buffer
	read := func(string, bool) ([]byte, error) {
		t.Fatal("non-interactive prompt read input")
		return nil, nil
	}
	if err := Offer(context.Background(), &out, read, false, client); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != Reminder {
		t.Fatalf("got %q", out.String())
	}
}

func TestRunRefusesWrongConfirmation(t *testing.T) {
	client := &recoveryOfferFake{}
	var out bytes.Buffer
	if err := Run(context.Background(), &out, scriptedReader(&out, "", false), client); err == nil {
		t.Fatal("wrong confirmation accepted")
	}
	if client.set != nil {
		t.Fatal("unconfirmed key installed")
	}
}

func TestPhraseInstallErrorKeepsBothPhrases(t *testing.T) {
	phrase, err := NewPhrase(bytes.NewReader(bytes.Repeat([]byte{7}, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	defer phrase.Clear()
	if !phrase.Confirms(" " + strings.ToLower(phrase.LastGroup()) + "\n") {
		t.Fatal("last group does not confirm")
	}
	err = phrase.Install(context.Background(), &recoveryOfferFake{setErr: errors.New("boom")})
	if err == nil || !strings.Contains(err.Error(), "keep both") {
		t.Fatalf("got %v", err)
	}
}

func TestTerminalReaderReadsLinesFromNonTerminal(t *testing.T) {
	var out bytes.Buffer
	read := TerminalReader(strings.NewReader("y\nABCD\n"), &out)
	first, _ := read("a? ", false)
	second, _ := read("b? ", true)
	if string(first) != "y" || string(second) != "ABCD" || out.String() != "a? b? " {
		t.Fatalf("got %q %q %q", first, second, out.String())
	}
	if IsTerminal(strings.NewReader("")) {
		t.Fatal("a string reader is not a terminal")
	}
}
