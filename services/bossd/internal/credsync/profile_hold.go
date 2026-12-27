package credsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// ErrProfileHeld means a third-party profile stays on this daemon because some
// enrolled device might be unable to open it. The account keeps working here,
// and the same call publishes it once every enrolled device can read it.
var ErrProfileHeld = errors.New("credential sync: third-party account not synced")

// ProfileHeldError names the enrolled devices that block a profile.
type ProfileHeldError struct {
	Devices []string
}

func (e *ProfileHeldError) Error() string {
	return fmt.Sprintf("%s: %s may run an older boss or be offline; update or start it and this account will sync on its own", ErrProfileHeld, strings.Join(e.Devices, ", "))
}

// Reason is the sentence the account list shows for a held profile: what is
// wrong and what fixes it. Device names are already cleaned for display.
func (e *ProfileHeldError) Reason() string {
	switch len(e.Devices) {
	case 1:
		return fmt.Sprintf("Not synced to your other machines: %s is offline or runs an older Bossanova; it syncs once every machine is updated and online.", e.Devices[0])
	default:
		return fmt.Sprintf("Not synced to your other machines: %s are offline or run an older Bossanova; it syncs once every machine is updated and online.", strings.Join(e.Devices, ", "))
	}
}

func (e *ProfileHeldError) Is(target error) bool { return target == ErrProfileHeld }

// ProfileHolds remembers, per local account, why a third-party profile has not
// been published. It is memory only: after a restart the next publish attempt
// fills it again, and until then an account shows no reason. A nil
// *ProfileHolds records nothing and reports no reason.
type ProfileHolds struct {
	mu      sync.Mutex
	reasons map[string]string
}

// NewProfileHolds returns an empty hold record.
func NewProfileHolds() *ProfileHolds { return &ProfileHolds{reasons: map[string]string{}} }

// Set records why the account's profile is held.
func (h *ProfileHolds) Set(localID, reason string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reasons[localID] = reason
}

// Clear forgets the account's hold, once it published or was removed.
func (h *ProfileHolds) Clear(localID string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.reasons, localID)
}

// Reason is the account's hold reason, or "" when nothing holds it.
func (h *ProfileHolds) Reason(localID string) string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reasons[localID]
}

// noteProfileHold keeps the hold record in step with a publish decision.
func (e *Engine) noteProfileHold(localID string, err error) {
	var held *ProfileHeldError
	switch {
	case err == nil:
		e.config.Holds.Clear(localID)
	case errors.As(err, &held):
		e.config.Holds.Set(localID, held.Reason())
	}
}

// requireProfileReaders refuses to publish a profile unless every enrolled,
// non-revoked device has been reported able to open it. A daemon that predates
// the profile kind cannot open the blob, and its key roll opens every account
// blob, so one unreadable profile would stop that daemon's roll and all of its
// syncing. The check runs at publish time, from a fresh device list, whose
// entries carry bosso's verdict (Device.IsUpstreamProfileReadable). A bosso that
// predates the verdict leaves it false, so the profile stays local.
func (e *Engine) requireProfileReaders(ctx context.Context, plain []byte) error {
	if kindOf(plain) != CredentialKindUpstreamProfile {
		return nil
	}
	devices, err := e.remote.ListDevices(ctx)
	if err != nil {
		return err
	}
	readers := map[string]bool{}
	for _, d := range devices {
		if d.IsUpstreamProfileReadable {
			readers[d.DaemonID] = true
		}
	}
	devices, roster, err := e.rosterDevices(devices)
	if err != nil {
		return err
	}
	recipients, err := e.recipients(devices, roster)
	if err != nil {
		return err
	}
	var held []string
	for _, d := range recipients {
		if d.DaemonID != e.config.DaemonID && !readers[d.DaemonID] {
			held = append(held, deviceName(d, roster))
		}
	}
	if len(held) > 0 {
		return &ProfileHeldError{Devices: held}
	}
	return nil
}

// deviceName is what the user knows the device as: its roster label, else its
// daemon ID. Both come from bosso or a peer, so each is cleaned for display.
func deviceName(d Device, roster map[string]core.Device) string {
	if label := core.DisplayText(roster[string(d.IdentityPublicKey)].Label); label != "" {
		return label
	}
	if id := displayableDaemonID(d.DaemonID); id != "" {
		return id
	}
	return "another device"
}
