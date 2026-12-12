package deviceroster

import (
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestJoinPayloadRoundTrip(t *testing.T) {
	_, pub := testSigningKey(0x44)
	seal := testSealingKey(0x55)

	cases := []struct {
		name    string
		payload JoinPayload
	}{
		{
			name: "browser_with_sealing",
			payload: JoinPayload{
				Version:    JoinPayloadVersion,
				RequestID:  "req_abc",
				DeviceKind: DeviceKindBrowser,
				SigningPub: pub,
				SealingPub: seal,
				Label:      "Chrome on Mac",
			},
		},
		{
			name: "cli_signing_only",
			payload: JoinPayload{
				Version:    JoinPayloadVersion,
				RequestID:  "req_cli",
				DeviceKind: DeviceKindCLI,
				SigningPub: pub,
				Label:      "",
			},
		},
		{
			name: "hosted_service_with_sealing",
			payload: JoinPayload{
				Version:    JoinPayloadVersion,
				RequestID:  "req_gateway",
				DeviceKind: DeviceKindHostedService,
				SigningPub: pub,
				SealingPub: seal,
				Label:      "Bossanova hosted MCP gateway",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := EncodeJoinPayload(tc.payload)
			if err != nil {
				t.Fatalf("EncodeJoinPayload error = %v", err)
			}
			if strings.Contains(encoded, "=") {
				t.Fatalf("encoded join payload contains base64 padding: %q", encoded)
			}
			got, err := DecodeJoinPayload(encoded)
			if err != nil {
				t.Fatalf("DecodeJoinPayload error = %v", err)
			}
			if !reflect.DeepEqual(got, tc.payload) {
				t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, tc.payload)
			}
		})
	}
}

func TestJoinPayloadDefaultsZeroVersionAndRejectsInvalid(t *testing.T) {
	_, pub := testSigningKey(0x44)
	encoded, err := EncodeJoinPayload(JoinPayload{
		RequestID:  "req_1",
		DeviceKind: DeviceKindMac,
		SigningPub: pub,
		Label:      "Mac App",
	})
	if err != nil {
		t.Fatalf("EncodeJoinPayload(Version=0) error = %v", err)
	}
	got, err := DecodeJoinPayload(encoded)
	if err != nil || got.Version != JoinPayloadVersion {
		t.Fatalf("DecodeJoinPayload got version %d err %v", got.Version, err)
	}

	badPayloads := []JoinPayload{
		{Version: 2, RequestID: "r", DeviceKind: DeviceKindCLI, SigningPub: pub},
		{Version: 1, RequestID: "", DeviceKind: DeviceKindCLI, SigningPub: pub},
		{Version: 1, RequestID: "r", DeviceKind: DeviceKind("bad"), SigningPub: pub},
		{Version: 1, RequestID: "r", DeviceKind: DeviceKindCLI, SigningPub: make([]byte, 16)},
		{Version: 1, RequestID: "r", DeviceKind: DeviceKindBrowser, SigningPub: pub, SealingPub: make([]byte, 16)},
		{Version: 1, RequestID: "r", DeviceKind: DeviceKindCLI, SigningPub: pub, Label: string([]byte{0xff})},
	}
	for i, p := range badPayloads {
		if _, err := EncodeJoinPayload(p); !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("badPayload[%d] error = %v, want ErrInvalidEntry", i, err)
		}
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	withTrailing := base64.RawURLEncoding.EncodeToString(append(append([]byte(nil), raw...), 0x00))
	wrongDomain := base64.RawURLEncoding.EncodeToString(append([]byte("bad\x00"), raw[len(DomainJoinPayload):]...))
	wrongVer := base64.RawURLEncoding.EncodeToString(frame(DomainJoinPayload, []byte{2}, []byte("r"), []byte("cli"), pub, nil, nil))
	wrongVerLen := base64.RawURLEncoding.EncodeToString(frame(DomainJoinPayload, []byte{1, 0}, []byte("r"), []byte("cli"), pub, nil, nil))

	badEncoded := []string{
		"",
		encoded + "=",
		encoded + "\n",
		"not*valid*base64url",
		withTrailing,
		wrongDomain,
		wrongVer,
		wrongVerLen,
	}
	for i, s := range badEncoded {
		if _, err := DecodeJoinPayload(s); !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("DecodeJoinPayload(badEncoded[%d]) error = %v, want ErrInvalidEntry", i, err)
		}
	}
}
