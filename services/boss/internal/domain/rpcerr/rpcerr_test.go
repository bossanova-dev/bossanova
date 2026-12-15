package rpcerr

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
)

func TestClassificationSurvivesWrapping(t *testing.T) {
	cause := errors.New("missing session")
	for _, kind := range []Kind{NotFound, FailedPrecondition, Unavailable, PermissionDenied, Unimplemented, DeadlineExceeded, AlreadyExists, ResourceExhausted, Internal, Unknown, InvalidArgument} {
		err := fmt.Errorf("operation: %w", New(kind, cause))
		if KindOf(err) != kind || !errors.Is(err, cause) || Message(err) != cause.Error() {
			t.Fatalf("lost classification or cause: %v", err)
		}
		if got := New(kind, cause).Error(); got != kind.String()+": missing session" {
			t.Fatalf("error = %q", got)
		}
	}
	if KindOf(nil) != Unknown || KindOf(cause) != Unknown || Message(nil) != "" || Message(cause) != cause.Error() || IsWireError(cause) {
		t.Fatal("plain error classification changed")
	}
}

type detailSource struct {
	error
	details []any
}

func (e detailSource) Unwrap() error     { return e.error }
func (e detailSource) RPCDetails() []any { return e.details }

type conflictDetail struct{ reason string }

func TestDetailFindsTypedDetailThroughWrapping(t *testing.T) {
	want := &conflictDetail{reason: "already shipped"}
	err := fmt.Errorf("create: %w", detailSource{error: errors.New("refused"), details: []any{"other", want}})
	got, ok := Detail[*conflictDetail](err)
	if !ok || got != want {
		t.Fatalf("Detail = %v, %v; want %v, true", got, ok, want)
	}
	if _, ok := Detail[int](err); ok {
		t.Fatal("Detail found a type that was never attached")
	}
	if got, ok := Detail[*conflictDetail](errors.New("plain")); ok || got != nil {
		t.Fatalf("plain error Detail = %v, %v; want nil, false", got, ok)
	}
	if _, ok := Detail[*conflictDetail](nil); ok {
		t.Fatal("nil error yielded a detail")
	}
}

func TestRosterUpgradeDetectionAndRemedies(t *testing.T) {
	t.Run("detects sentinels and wire messages from current and older bossd", func(t *testing.T) {
		restore := SetUpgradeInstallProbes(
			func() (string, error) { return "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", nil },
			func() bool { return false },
		)
		t.Cleanup(restore)

		cases := []struct {
			name         string
			err          error
			wantHeadline string
			wantSentinel error
		}{
			{
				name:         "device sentinel direct",
				err:          fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing"),
				wantHeadline: DeviceRosterUpgradeHeadline,
				wantSentinel: deviceroster.ErrUnknownEntryKind,
			},
			{
				name:         "device sentinel wrapped in rpcerr",
				err:          New(FailedPrecondition, fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing")),
				wantHeadline: DeviceRosterUpgradeHeadline,
				wantSentinel: deviceroster.ErrUnknownEntryKind,
			},
			{
				name:         "device wire string from current bossd",
				err:          New(FailedPrecondition, errors.New(deviceroster.ErrUnknownEntryKind.Error()+`: unknown kind "set_sealing"`)),
				wantHeadline: DeviceRosterUpgradeHeadline,
			},
			{
				name:         "device wire string wrapped by orgroster lookup failure",
				err:          New(FailedPrecondition, errors.New(`orgroster: user device roster unavailable (seq 1: user "alice" roster lookup failed): verify member "alice": `+deviceroster.ErrUnknownEntryKind.Error()+`: unknown kind "future"`)),
				wantHeadline: DeviceRosterUpgradeHeadline,
			},
			{
				name:         "device legacy wire string from older bossd",
				err:          New(FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "set_sealing"`)),
				wantHeadline: DeviceRosterUpgradeHeadline,
			},
			{
				name:         "org sentinel direct",
				err:          fmt.Errorf("%w: unknown kind %q", orgroster.ErrUnknownEntryKind, "future_org_kind"),
				wantHeadline: OrganizationRosterUpgradeHeadline,
				wantSentinel: orgroster.ErrUnknownEntryKind,
			},
			{
				name:         "org wire string from current bossd",
				err:          New(FailedPrecondition, errors.New(orgroster.ErrUnknownEntryKind.Error()+` (seq 2: unknown kind "future_org_kind")`)),
				wantHeadline: OrganizationRosterUpgradeHeadline,
			},
			{
				name:         "org legacy decode wire string from older bossd",
				err:          New(FailedPrecondition, errors.New(`orgroster: invalid entry: unknown kind "future_org_kind"`)),
				wantHeadline: OrganizationRosterUpgradeHeadline,
			},
			{
				name:         "org legacy verify wire string from older bossd",
				err:          New(FailedPrecondition, errors.New(`orgroster: invalid entry (seq 3: unknown kind "future_org_kind")`)),
				wantHeadline: OrganizationRosterUpgradeHeadline,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				headline, ok := RosterUpgradeHeadline(tc.err)
				if !ok || headline != tc.wantHeadline {
					t.Fatalf("RosterUpgradeHeadline(%v) = %q, %v; want %q, true", tc.err, headline, ok, tc.wantHeadline)
				}
				msg, ok := RosterUpgradeMessage(tc.err)
				if !ok || !strings.Contains(msg, tc.wantHeadline) || !strings.Contains(msg, "brew upgrade bossanova") {
					t.Fatalf("RosterUpgradeMessage(%v) = %q, %v; want headline + brew upgrade", tc.err, msg, ok)
				}
				if strings.Contains(msg, "unknown kind") {
					t.Fatalf("RosterUpgradeMessage(%v) leaked raw unknown kind: %q", tc.err, msg)
				}
				formatted := FormatRosterUpgradeError(tc.err)
				if formatted == nil || formatted.Error() != msg {
					t.Fatalf("FormatRosterUpgradeError(%v) = %v; want %q", tc.err, formatted, msg)
				}
				if tc.wantSentinel != nil && !errors.Is(formatted, tc.wantSentinel) {
					t.Fatalf("FormatRosterUpgradeError(%v) lost sentinel %v", tc.err, tc.wantSentinel)
				}
			})
		}
	})

	t.Run("non-matching errors are left untouched", func(t *testing.T) {
		for _, err := range []error{
			nil,
			errors.New("plain error"),
			fmt.Errorf("%w: empty kind", deviceroster.ErrInvalidEntry),
			fmt.Errorf("%w: empty kind", orgroster.ErrInvalidEntry),
			New(FailedPrecondition, errors.New("deviceroster: invalid entry: truncated")),
			New(FailedPrecondition, errors.New(`orgroster: invalid entry (seq 2: unverified unknown kind "future_kind")`)),
			errors.Join(
				errors.New("orgroster: bad signature (seq 2: signature verification failed)"),
				errors.New(`orgroster: invalid entry (seq 2: unverified unknown kind ": unknown kind \"spoof\"")`),
			),
			New(FailedPrecondition, errors.New(`deviceroster: bad signature: `+deviceroster.ErrUnknownEntryKind.Error()+` signature invalid at seq 1`)),
			New(FailedPrecondition, errors.New(`deviceroster: bad signature: `+orgroster.ErrUnknownEntryKind.Error()+` signature invalid at seq 1`)),
			New(FailedPrecondition, errors.New(`deviceroster: wrong user scope: seq 1 has scope "`+deviceroster.ErrUnknownEntryKind.Error()+`", want "user_1"`)),
			New(FailedPrecondition, errors.New(`deviceroster: unauthorized signer: unknown signer "`+deviceroster.ErrUnknownEntryKind.Error()+`"`)),
			New(FailedPrecondition, errors.New(`deviceroster: signer is revoked: "`+orgroster.ErrUnknownEntryKind.Error()+`"`)),
			New(FailedPrecondition, errors.New(`deviceroster: invalid genesis entry: first entry kind "`+deviceroster.ErrUnknownEntryKind.Error()+`", want genesis`)),
			New(FailedPrecondition, errors.New(`orgroster: invalid found entry (seq 0: first entry kind "`+orgroster.ErrUnknownEntryKind.Error()+`", want found)`)),
		} {
			if headline, ok := RosterUpgradeHeadline(err); ok || headline != "" {
				t.Fatalf("RosterUpgradeHeadline(%v) = %q, %v; want false", err, headline, ok)
			}
			if got := FormatRosterUpgradeError(err); got != err {
				t.Fatalf("FormatRosterUpgradeError(%v) = %v; want unchanged", err, got)
			}
		}
	})

	t.Run("remedy distinguishes homebrew, release, and dev builds", func(t *testing.T) {
		t.Run("homebrew", func(t *testing.T) {
			restore := SetUpgradeInstallProbes(
				func() (string, error) { return "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", nil },
				func() bool { return false },
			)
			t.Cleanup(restore)
			want := "Run 'brew upgrade bossanova' and 'boss daemon restart'."
			if got := RosterUpgradeRemedy(); got != want {
				t.Fatalf("RosterUpgradeRemedy() = %q, want %q", got, want)
			}
		})
		t.Run("release build", func(t *testing.T) {
			restore := SetUpgradeInstallProbes(
				func() (string, error) { return "/usr/local/bin/boss", nil },
				func() bool { return true },
			)
			t.Cleanup(restore)
			want := "Run 'brew upgrade bossanova' and 'boss daemon restart'."
			if got := RosterUpgradeRemedy(); got != want {
				t.Fatalf("RosterUpgradeRemedy() = %q, want %q", got, want)
			}
		})
		t.Run("dev build", func(t *testing.T) {
			restore := SetUpgradeInstallProbes(
				func() (string, error) { return "/Users/alice/Code/bossanova/bin/boss", nil },
				func() bool { return false },
			)
			t.Cleanup(restore)
			got := RosterUpgradeRemedy()
			if !strings.Contains(got, "Rebuild and restart") || !strings.Contains(got, "brew upgrade bossanova") || !strings.Contains(got, "boss daemon restart") {
				t.Fatalf("RosterUpgradeRemedy() = %q, want rebuild-and-restart + brew/daemon-restart guidance", got)
			}
		})
		t.Run("remote host ignores local install probes", func(t *testing.T) {
			restore := SetUpgradeInstallProbes(
				func() (string, error) {
					t.Fatal("remote host remedy must not probe local os.Executable")
					return "", nil
				},
				func() bool {
					t.Fatal("remote host remedy must not probe local buildinfo.IsReleaseBuild")
					return false
				},
			)
			t.Cleanup(restore)
			err := New(FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "set_sealing"`))
			msg, ok := RosterUpgradeMessageForHost(err, "devbox.example")
			if !ok {
				t.Fatal("RosterUpgradeMessageForHost returned false")
			}
			if strings.Contains(msg, "on this machine") {
				t.Fatalf("remote message %q must not say 'on this machine'", msg)
			}
			for _, want := range []string{"Upgrade Bossanova on devbox.example:", "On devbox.example,", "brew upgrade bossanova", "boss daemon restart", "rebuild and restart"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("remote message %q missing %q", msg, want)
				}
			}
		})
	})

	t.Run("message-only detection handles older bossd problem strings", func(t *testing.T) {
		if h, ok := RosterUpgradeHeadlineForMessage(`device roster sync failed: deviceroster: invalid entry: unknown kind "set_sealing"`); !ok || h != DeviceRosterUpgradeHeadline {
			t.Fatalf("got %q, %v; want device headline", h, ok)
		}
		if h, ok := RosterUpgradeHeadlineForMessage(`organization roster not verified: orgroster: invalid entry (seq 2: unknown kind "future")`); !ok || h != OrganizationRosterUpgradeHeadline {
			t.Fatalf("got %q, %v; want org headline", h, ok)
		}
		if h, ok := RosterUpgradeHeadlineForMessage("device roster sync failed: boom"); ok || h != "" {
			t.Fatalf("got %q, %v; want false", h, ok)
		}
	})
}
