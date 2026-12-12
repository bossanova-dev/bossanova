package ui

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func encodeTestJoinPayload(t *testing.T, kind deviceroster.DeviceKind, label string) string {
	t.Helper()
	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	for i := range pub {
		pub[i] = byte(i + 1)
	}
	encoded, err := deviceroster.EncodeJoinPayload(deviceroster.JoinPayload{
		RequestID:  "req-1",
		DeviceKind: kind,
		SigningPub: pub,
		Label:      label,
	})
	if err != nil {
		t.Fatalf("EncodeJoinPayload: %v", err)
	}
	return encoded
}

func TestDeviceJoinNavigationMessages(t *testing.T) {
	sw := SwitchViewMsg{
		View:          ViewSecurityAccess,
		JoinRequestID: "join-42",
	}
	if sw.JoinRequestID != "join-42" {
		t.Fatalf("SwitchViewMsg.JoinRequestID = %q, want %q", sw.JoinRequestID, "join-42")
	}

	closed := DeviceJoinClosedMsg{ReturnView: ViewHome}
	if closed.ReturnView != ViewHome {
		t.Fatalf("DeviceJoinClosedMsg.ReturnView = %v, want %v", closed.ReturnView, ViewHome)
	}
}

func TestDeviceJoinDeviceInfo(t *testing.T) {
	browserPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
	browserControlPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindBrowser, "\x1b[31mWork\nBrowser\x1b[0m")
	browserEmptyPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindBrowser, "")
	daemonEmptyPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindDaemon, "")
	hostedEmptyPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindHostedService, "")
	hostedNamedPayload := encodeTestJoinPayload(t, deviceroster.DeviceKindHostedService, "Hosted MCP")

	cases := []struct {
		name      string
		join      *pb.LocalDeviceJoinRequest
		wantLabel string
		wantKind  deviceroster.DeviceKind
	}{
		{
			name:      "nil join falls back to browser",
			join:      nil,
			wantLabel: "A browser",
			wantKind:  "",
		},
		{
			name: "uses signed payload label even when unverified relay label differs",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDeviceLabel: "Spoofed Work Chrome",
				RequesterPayload:     browserPayload,
			},
			wantLabel: "Safari on macOS",
			wantKind:  deviceroster.DeviceKindBrowser,
		},
		{
			name: "sanitizes control sequences from payload label",
			join: &pb.LocalDeviceJoinRequest{
				RequesterPayload: browserControlPayload,
			},
			wantLabel: "[31mWorkBrowser[0m",
			wantKind:  deviceroster.DeviceKindBrowser,
		},
		{
			name: "ignores unverified relay label when payload label is empty",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDeviceLabel: "Spoofed Browser",
				RequesterPayload:     browserEmptyPayload,
			},
			wantLabel: "A browser",
			wantKind:  deviceroster.DeviceKindBrowser,
		},
		{
			name: "hosted service fallback label when payload label is empty",
			join: &pb.LocalDeviceJoinRequest{
				RequesterPayload: hostedEmptyPayload,
			},
			wantLabel: "Hosted service",
			wantKind:  deviceroster.DeviceKindHostedService,
		},
		{
			name: "hosted service preserves payload label when present",
			join: &pb.LocalDeviceJoinRequest{
				RequesterPayload: hostedNamedPayload,
			},
			wantLabel: "Hosted MCP",
			wantKind:  deviceroster.DeviceKindHostedService,
		},
		{
			name: "daemon fallback label when payload label is empty",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDeviceLabel: "Spoofed Computer",
				RequesterPayload:     daemonEmptyPayload,
			},
			wantLabel: "A computer",
			wantKind:  deviceroster.DeviceKindDaemon,
		},
		{
			name: "invalid payload ignores unverified relay label and falls back to browser",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDeviceLabel: "Spoofed Laptop",
				RequesterPayload:     "not-a-valid-payload",
			},
			wantLabel: "A browser",
			wantKind:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLabel, gotKind := JoinDeviceInfo(tc.join)
			if gotLabel != tc.wantLabel || gotKind != tc.wantKind {
				t.Fatalf("JoinDeviceInfo() = (%q, %q), want (%q, %q)", gotLabel, gotKind, tc.wantLabel, tc.wantKind)
			}
		})
	}
}

func TestDeviceJoinDeviceKindLabel(t *testing.T) {
	cases := []struct {
		kind deviceroster.DeviceKind
		want string
	}{
		{deviceroster.DeviceKindBrowser, "Browser"},
		{deviceroster.DeviceKindDaemon, "Computer"},
		{deviceroster.DeviceKindHostedService, "Hosted service"},
		{deviceroster.DeviceKindCLI, "cli"},
		{deviceroster.DeviceKindMac, "mac"},
		{deviceroster.DeviceKind("\x1b[31mcustom\n"), "[31mcustom"},
		{"", "Device"},
		{"\n\t ", "Device"},
	}

	for _, tc := range cases {
		if got := JoinDeviceKindLabel(tc.kind); got != tc.want {
			t.Errorf("JoinDeviceKindLabel(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

func TestDeviceJoinFormatRequesterAndOwnerNote(t *testing.T) {
	if got := FormatJoinRequester(nil); got != "" {
		t.Errorf("FormatJoinRequester(nil) = %q, want empty", got)
	}
	if got := FormatJoinRequester(&pb.LocalDeviceJoinRequest{RequesterDisplayName: "  \n\t "}); got != "" {
		t.Errorf("FormatJoinRequester(blank) = %q, want empty", got)
	}
	if got := FormatJoinRequester(&pb.LocalDeviceJoinRequest{RequesterDisplayName: "Alice\nSmith"}); got != "AliceSmith" {
		t.Errorf("FormatJoinRequester(control) = %q, want %q", got, "AliceSmith")
	}
	if got := FormatJoinRequester(&pb.LocalDeviceJoinRequest{RequesterDisplayName: "Alice Smith"}); got != "Alice Smith" {
		t.Errorf("FormatJoinRequester(normal) = %q, want %q", got, "Alice Smith")
	}

	if got := FormatJoinOwnerNote("Acme Corp"); got != "You can approve this as an owner of Acme Corp." {
		t.Errorf("FormatJoinOwnerNote(org) = %q", got)
	}
	if got := FormatJoinOwnerNote(""); got != "You can approve this as an organization owner." {
		t.Errorf("FormatJoinOwnerNote(empty) = %q", got)
	}
	if got := FormatJoinOwnerNote(" \n\t "); got != "You can approve this as an organization owner." {
		t.Errorf("FormatJoinOwnerNote(blank) = %q", got)
	}
}

func TestDeviceJoinFormatLocation(t *testing.T) {
	cases := []struct {
		name       string
		loc        *pb.ApproximateLocation
		wantLoc    string
		wantPrefix string
		wantJoined string
	}{
		{
			name:       "nil location",
			loc:        nil,
			wantLoc:    "Location unknown",
			wantPrefix: "",
			wantJoined: "Location unknown",
		},
		{
			name:       "empty location",
			loc:        &pb.ApproximateLocation{},
			wantLoc:    "Location unknown",
			wantPrefix: "",
			wantJoined: "Location unknown",
		},
		{
			name: "full location and prefix",
			loc: &pb.ApproximateLocation{
				City:          "Melbourne",
				Region:        "Victoria",
				CountryCode:   "AU",
				NetworkPrefix: "203.0.113.0/24",
			},
			wantLoc:    "Near Melbourne, Victoria, AU (approximate, from the network address)",
			wantPrefix: "203.0.113.0/24",
			wantJoined: "Near Melbourne, Victoria, AU (approximate, from the network address) · 203.0.113.0/24",
		},
		{
			name: "partial location without region or prefix",
			loc: &pb.ApproximateLocation{
				City:        "London",
				CountryCode: "GB",
			},
			wantLoc:    "Near London, GB (approximate, from the network address)",
			wantPrefix: "",
			wantJoined: "Near London, GB (approximate, from the network address)",
		},
		{
			name: "unknown location with network prefix",
			loc: &pb.ApproximateLocation{
				NetworkPrefix: "198.51.100.0/24",
			},
			wantLoc:    "Location unknown",
			wantPrefix: "198.51.100.0/24",
			wantJoined: "Location unknown · 198.51.100.0/24",
		},
		{
			name: "control characters stripped",
			loc: &pb.ApproximateLocation{
				City:          "Sydney\n",
				Region:        "\t ",
				CountryCode:   "AU",
				NetworkPrefix: "2001:db8::/32\r",
			},
			wantLoc:    "Near Sydney, AU (approximate, from the network address)",
			wantPrefix: "2001:db8::/32",
			wantJoined: "Near Sydney, AU (approximate, from the network address) · 2001:db8::/32",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatJoinLocation(tc.loc); got != tc.wantLoc {
				t.Errorf("FormatJoinLocation() = %q, want %q", got, tc.wantLoc)
			}
			if got := FormatJoinNetworkPrefix(tc.loc); got != tc.wantPrefix {
				t.Errorf("FormatJoinNetworkPrefix() = %q, want %q", got, tc.wantPrefix)
			}
			if got := FormatJoinLocationWithPrefix(tc.loc); got != tc.wantJoined {
				t.Errorf("FormatJoinLocationWithPrefix() = %q, want %q", got, tc.wantJoined)
			}
		})
	}
}

func TestDeviceJoinFormatRowDetail(t *testing.T) {
	cases := []struct {
		name string
		join *pb.LocalDeviceJoinRequest
		want string
	}{
		{
			name: "requester and full location with prefix",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDisplayName: "Alice Smith",
				RequesterLocation: &pb.ApproximateLocation{
					City:          "Melbourne",
					Region:        "VIC",
					CountryCode:   "AU",
					NetworkPrefix: "203.0.113.0/24",
				},
			},
			want: "Alice Smith · Near Melbourne, VIC, AU (approximate, from the network address) · 203.0.113.0/24",
		},
		{
			name: "no requester with location",
			join: &pb.LocalDeviceJoinRequest{
				RequesterLocation: &pb.ApproximateLocation{
					City:        "Sydney",
					CountryCode: "AU",
				},
			},
			want: "Near Sydney, AU (approximate, from the network address)",
		},
		{
			name: "requester with unknown location",
			join: &pb.LocalDeviceJoinRequest{
				RequesterDisplayName: "Bob",
			},
			want: "Bob · Location unknown",
		},
		{
			name: "nil join",
			join: nil,
			want: "Location unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatJoinRowDetail(tc.join); got != tc.want {
				t.Errorf("FormatJoinRowDetail() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDeviceJoinCodeValidationAndFormatting(t *testing.T) {
	valid := []string{"000000", "123456", "987654"}
	for _, code := range valid {
		if !ValidJoinCode(code) {
			t.Errorf("ValidJoinCode(%q) = false, want true", code)
		}
	}

	invalid := []string{"", "12345", "1234567", "12345a", "123 45", "١٢٣٤٥٦"}
	for _, code := range invalid {
		if ValidJoinCode(code) {
			t.Errorf("ValidJoinCode(%q) = true, want false", code)
		}
	}

	if got := FormatJoinCode("123456"); got != "123 456" {
		t.Errorf("FormatJoinCode(\"123456\") = %q, want %q", got, "123 456")
	}
	if got := FormatJoinCode("12345"); got != "12345" {
		t.Errorf("FormatJoinCode(\"12345\") = %q, want %q", got, "12345")
	}
	if got := FormatJoinCode(""); got != "" {
		t.Errorf("FormatJoinCode(\"\") = %q, want empty", got)
	}
}

func TestDeviceJoinCountdown(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		join *pb.LocalDeviceJoinRequest
		want string
	}{
		{
			name: "nil join clamps to zero",
			join: nil,
			want: "0:00",
		},
		{
			name: "missing expiry clamps to zero",
			join: &pb.LocalDeviceJoinRequest{},
			want: "0:00",
		},
		{
			name: "past expiry clamps to zero",
			join: &pb.LocalDeviceJoinRequest{ExpiresAt: timestamppb.New(now.Add(-5 * time.Second))},
			want: "0:00",
		},
		{
			name: "five seconds left",
			join: &pb.LocalDeviceJoinRequest{ExpiresAt: timestamppb.New(now.Add(5 * time.Second))},
			want: "0:05",
		},
		{
			name: "four minutes thirty two seconds left",
			join: &pb.LocalDeviceJoinRequest{ExpiresAt: timestamppb.New(now.Add(4*time.Minute + 32*time.Second))},
			want: "4:32",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := JoinCountdown(tc.join, now); got != tc.want {
				t.Errorf("JoinCountdown() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDeviceJoinClaimedErrorClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "already exists kind",
			err:  rpcerr.New(rpcerr.AlreadyExists, errors.New("join request claimed")),
			want: true,
		},
		{
			name: "failed precondition out of order",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("device join request step is out of order")),
			want: true,
		},
		{
			name: "failed precondition already claimed",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("request was already claimed by another device")),
			want: true,
		},
		{
			name: "failed precondition committed",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("join request is already committed")),
			want: true,
		},
		{
			name: "failed precondition expired is not claimed",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("device join request expired")),
			want: false,
		},
		{
			name: "failed precondition already expired is excluded",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("join request already expired")),
			want: false,
		},
		{
			name: "failed precondition canceled is excluded",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("device join verification failed: request expired or canceled")),
			want: false,
		},
		{
			name: "failed precondition not a roster member is excluded",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("not a roster member")),
			want: false,
		},
		{
			name: "failed precondition not member with already is excluded",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("already not member of roster")),
			want: false,
		},
		{
			name: "failed precondition unrelated message",
			err:  rpcerr.New(rpcerr.FailedPrecondition, errors.New("device roster head mismatch")),
			want: false,
		},
		{
			name: "unavailable error is not claimed",
			err:  rpcerr.New(rpcerr.Unavailable, errors.New("already committed")),
			want: false,
		},
		{
			name: "plain non-rpc error is not claimed",
			err:  errors.New("out of order"),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsJoinClaimedError(tc.err); got != tc.want {
				t.Errorf("IsJoinClaimedError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
