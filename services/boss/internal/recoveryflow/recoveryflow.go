// Package recoveryflow decides whether a person still needs a recovery phrase
// and creates one. Every boss surface that asks — `boss login`, `boss devices
// recovery setup`, the TUI prompt and `boss daemon doctor` — goes through
// Needed and Phrase, so they cannot disagree about when to ask or how the
// phrase is made.
package recoveryflow

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"golang.org/x/term"
)

// SetupCommand is the command that sets up or rotates a recovery phrase.
const SetupCommand = "boss devices recovery setup"

// memberStatus is the daemon's membership state when it is an active device on
// its verified roster, the only state in which it can sign a recovery key.
const memberStatus = "member"

// Lister reads this daemon's verified roster.
type Lister interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
}

// Setter installs a recovery public key on the verified roster.
type Setter interface {
	SetRecoveryKey(context.Context, *pb.SetRecoveryKeyRequest) error
}

// Client is the daemon access a setup prompt needs.
type Client interface {
	Lister
	Setter
}

// Needed reports whether the person should be asked to set up a recovery
// phrase: this daemon is an active member of a verified roster that has no
// recovery key. A daemon that is not a member cannot set the key, so it is
// never asked.
func Needed(roster *pb.ListRosterDevicesResponse) bool {
	return roster != nil && roster.GetMembershipStatus() == memberStatus && !roster.GetHasRecoveryKey()
}

// Phrase is a freshly generated recovery phrase and its key pair. The private
// half never leaves this process; Clear wipes it.
type Phrase struct {
	text string
	key  ed25519.PrivateKey
}

// NewPhrase generates a recovery phrase from random.
func NewPhrase(random io.Reader) (*Phrase, error) {
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := io.ReadFull(random, seed); err != nil {
		return nil, err
	}
	text, err := core.EncodeRecoveryPhrase(seed)
	if err != nil {
		return nil, err
	}
	return &Phrase{text: text, key: ed25519.NewKeyFromSeed(seed)}, nil
}

// Text is the phrase to show the person, once.
func (p *Phrase) Text() string { return p.text }

// LastGroup is the group the person types back to confirm they saved it.
func (p *Phrase) LastGroup() string {
	groups := strings.Fields(p.text)
	return groups[len(groups)-1]
}

// Confirms reports whether input is the phrase's last group.
func (p *Phrase) Confirms(input string) bool {
	return strings.EqualFold(strings.TrimSpace(input), p.LastGroup())
}

// Install sends only the public key to the daemon. An error leaves the outcome
// unknown, so the message tells the person to keep both phrases.
func (p *Phrase) Install(ctx context.Context, setter Setter) error {
	public := ed25519.PublicKey(p.key[ed25519.SeedSize:])
	if err := setter.SetRecoveryKey(ctx, &pb.SetRecoveryKeyRequest{PublicKey: public}); err != nil {
		return fmt.Errorf("recovery key may have changed despite this error; keep both your previous and new phrases and run boss devices recovery verify to check which one is current: %w", err)
	}
	return nil
}

// Clear wipes the private key and forgets the phrase.
func (p *Phrase) Clear() {
	clear(p.key)
	p.text = ""
}

// Reader reads one answer from the person; hidden answers are not echoed.
type Reader func(prompt string, hidden bool) ([]byte, error)

// Run shows a new phrase once, asks for its last group and installs it.
func Run(ctx context.Context, out io.Writer, read Reader, setter Setter) error {
	phrase, err := NewPhrase(rand.Reader)
	if err != nil {
		return err
	}
	defer phrase.Clear()
	if _, err = fmt.Fprintf(out, "Keep this phrase somewhere safe, separate from your devices. Anyone with it can add a device.\nThis replaces your previous recovery key. The phrase is shown only once.\nRecovery phrase:\n%s\n", phrase.Text()); err != nil {
		return err
	}
	confirmation, err := read("Type the last group to confirm you saved it: ", true)
	if err != nil {
		return err
	}
	defer clear(confirmation)
	if !phrase.Confirms(string(confirmation)) {
		return errors.New("recovery key not changed: confirmation did not match")
	}
	if err = phrase.Install(ctx, setter); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Recovery key set. Your previous phrase no longer works.")
	return err
}

// ListTimeout bounds the roster read a prompt makes before asking anything; a
// roster sync can reach the cloud, but a setup path must not hang on it.
const ListTimeout = 15 * time.Second

// Reminder is the line shown when a person skips the prompt or cannot answer it.
const Reminder = "No recovery phrase yet. If you lose every device you will be locked out of your encrypted sessions. Run " + SetupCommand + " to set one up; you will be asked again until you do."

// Offer asks the person to set up a recovery phrase when Needed says so. It
// stays silent when the roster cannot be read, since it cannot tell whether a
// phrase exists. When interactive is false it prints the reminder instead of
// asking. Skipping prints the reminder; the next setup asks again.
func Offer(ctx context.Context, out io.Writer, read Reader, interactive bool, client Client) error {
	listCtx, cancel := context.WithTimeout(ctx, ListTimeout)
	roster, err := client.ListRosterDevices(listCtx)
	cancel()
	if err != nil || !Needed(roster) {
		return nil
	}
	if !interactive {
		_, err = fmt.Fprintln(out, Reminder)
		return err
	}
	if _, err = fmt.Fprintln(out, "\nSet up a recovery phrase. If you lose every device, it is the only way back into your encrypted sessions."); err != nil {
		return err
	}
	answer, err := read("Set it up now? [Y/n] ", false)
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(string(answer))) {
	case "", "y", "yes":
		return Run(ctx, out, read, client)
	default:
		_, err = fmt.Fprintln(out, Reminder)
		return err
	}
}

// TerminalReader reads answers from in, hiding hidden ones when in is a terminal.
func TerminalReader(in io.Reader, out io.Writer) Reader {
	buffered := bufio.NewReader(io.LimitReader(in, 4096))
	return func(prompt string, hidden bool) ([]byte, error) {
		if _, err := fmt.Fprint(out, prompt); err != nil {
			return nil, err
		}
		if file, ok := in.(*os.File); ok && hidden && term.IsTerminal(int(file.Fd())) {
			input, err := term.ReadPassword(int(file.Fd()))
			_, writeErr := fmt.Fprintln(out)
			if err != nil {
				clear(input)
				return nil, errors.New("could not read recovery input")
			}
			if writeErr != nil {
				clear(input)
				return nil, writeErr
			}
			return input, nil
		}
		input, err := buffered.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			clear(input)
			return nil, errors.New("could not read recovery input")
		}
		return bytes.TrimSpace(input), nil
	}
}

// IsTerminal reports whether in is an interactive terminal.
func IsTerminal(in io.Reader) bool {
	file, ok := in.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}
