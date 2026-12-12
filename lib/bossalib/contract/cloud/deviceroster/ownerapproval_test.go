package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type ownerApprovalVectorFile struct {
	Description string                `json:"description"`
	Vectors     []ownerApprovalVector `json:"vectors"`
}

type ownerApprovalVector struct {
	Name                string `json:"name"`
	SeedHex             string `json:"seed_hex"`
	PublicKeyHex        string `json:"public_key_hex"`
	OrganizationID      string `json:"organization_id"`
	RequesterUserID     string `json:"requester_user_id"`
	RequestID           string `json:"request_id"`
	RequesterPayloadHex string `json:"requester_payload_hex"`
	RequesterNonceHex   string `json:"requester_nonce_hex"`
	ApproverNonceHex    string `json:"approver_nonce_hex"`
	ApproverDeviceID    string `json:"approver_device_id"`
	StatementHex        string `json:"statement_hex"`
	SignatureHex        string `json:"signature_hex"`
}

func TestOwnerApprovalVectors(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "owner-approval.json"))
	if err != nil {
		t.Fatalf("read testdata/owner-approval.json: %v", err)
	}
	var vf ownerApprovalVectorFile
	if err := json.Unmarshal(raw, &vf); err != nil {
		t.Fatalf("unmarshal vectors: %v", err)
	}
	if len(vf.Vectors) == 0 {
		t.Fatal("expected at least one owner approval vector")
	}

	for _, tc := range vf.Vectors {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			seed := mustDecodeHex(t, tc.SeedHex)
			priv := ed25519.NewKeyFromSeed(seed)
			pub := priv.Public().(ed25519.PublicKey)

			wantPub := mustDecodeHex(t, tc.PublicKeyHex)
			if !bytes.Equal(pub, wantPub) {
				t.Fatalf("public key mismatch:\ngot:  %x\nwant: %x", pub, wantPub)
			}

			approval := OwnerApproval{
				OrganizationID:   tc.OrganizationID,
				RequesterUserID:  tc.RequesterUserID,
				RequestID:        tc.RequestID,
				RequesterPayload: mustDecodeHex(t, tc.RequesterPayloadHex),
				RequesterNonce:   mustDecodeHex(t, tc.RequesterNonceHex),
				ApproverNonce:    mustDecodeHex(t, tc.ApproverNonceHex),
				ApproverDeviceID: tc.ApproverDeviceID,
			}

			stmt, err := EncodeOwnerApprovalStatement(approval)
			if err != nil {
				t.Fatalf("EncodeOwnerApprovalStatement: %v", err)
			}
			wantStmt := mustDecodeHex(t, tc.StatementHex)
			if !bytes.Equal(stmt, wantStmt) {
				t.Fatalf("statement mismatch:\ngot:  %x\nwant: %x", stmt, wantStmt)
			}

			sig, err := SignOwnerApproval(approval, priv)
			if err != nil {
				t.Fatalf("SignOwnerApproval: %v", err)
			}
			wantSig := mustDecodeHex(t, tc.SignatureHex)
			if !bytes.Equal(sig, wantSig) {
				t.Fatalf("signature mismatch:\ngot:  %x\nwant: %x", sig, wantSig)
			}

			if err := VerifyOwnerApproval(approval, sig, pub); err != nil {
				t.Fatalf("VerifyOwnerApproval valid vector: %v", err)
			}
		})
	}
}

func TestOwnerApprovalRejectsMutations(t *testing.T) {
	t.Parallel()
	seed := bytes.Repeat([]byte{0x42}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	base := OwnerApproval{
		OrganizationID:   "org_01",
		RequesterUserID:  "usr_member_01",
		RequestID:        "req_01",
		RequesterPayload: []byte("opaque-requester-payload"),
		RequesterNonce:   bytes.Repeat([]byte{0x11}, NonceSize),
		ApproverNonce:    bytes.Repeat([]byte{0x22}, NonceSize),
		ApproverDeviceID: "dev_approver_01",
	}

	sig, err := SignOwnerApproval(base, priv)
	if err != nil {
		t.Fatalf("SignOwnerApproval: %v", err)
	}
	if err := VerifyOwnerApproval(base, sig, pub); err != nil {
		t.Fatalf("VerifyOwnerApproval base: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(a OwnerApproval) OwnerApproval
	}{
		{
			name: "changed organization",
			mutate: func(a OwnerApproval) OwnerApproval {
				a.OrganizationID = "org_02"
				return a
			},
		},
		{
			name: "changed requester user id",
			mutate: func(a OwnerApproval) OwnerApproval {
				a.RequesterUserID = "usr_member_02"
				return a
			},
		},
		{
			name: "changed request id",
			mutate: func(a OwnerApproval) OwnerApproval {
				a.RequestID = "req_02"
				return a
			},
		},
		{
			name: "changed requester payload",
			mutate: func(a OwnerApproval) OwnerApproval {
				a.RequesterPayload = []byte("tampered-requester-payload")
				return a
			},
		},
		{
			name: "changed requester nonce",
			mutate: func(a OwnerApproval) OwnerApproval {
				n := cloneBytes(a.RequesterNonce)
				n[0] ^= 0x01
				a.RequesterNonce = n
				return a
			},
		},
		{
			name: "changed approver nonce",
			mutate: func(a OwnerApproval) OwnerApproval {
				n := cloneBytes(a.ApproverNonce)
				n[0] ^= 0x01
				a.ApproverNonce = n
				return a
			},
		},
		{
			name: "changed approver device id",
			mutate: func(a OwnerApproval) OwnerApproval {
				a.ApproverDeviceID = "dev_other"
				return a
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := VerifyOwnerApproval(tc.mutate(base), sig, pub)
			if !errors.Is(err, ErrBadSignature) {
				t.Fatalf("expected ErrBadSignature for %s, got %v", tc.name, err)
			}
		})
	}

	// Wrong public key also fails.
	otherPub := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x99}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	if err := VerifyOwnerApproval(base, sig, otherPub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expected ErrBadSignature for wrong public key, got %v", err)
	}
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}
