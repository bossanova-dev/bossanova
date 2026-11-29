package deviceroster

import (
	"bytes"
	"regexp"
	"testing"
)

var sasPattern = regexp.MustCompile(`^[0-9]{6}$`)

func TestCommitAndVerifyCommit(t *testing.T) {
	nonceA := bytes.Repeat([]byte{0x41}, NonceSize)
	commit, err := Commit(nonceA)
	if err != nil {
		t.Fatalf("Commit error = %v", err)
	}
	if !VerifyCommit(commit[:], nonceA) {
		t.Fatal("VerifyCommit returned false for valid commit")
	}

	alteredCommit := commit
	alteredCommit[0] ^= 0x01
	if VerifyCommit(alteredCommit[:], nonceA) {
		t.Fatal("VerifyCommit returned true for altered commit")
	}

	alteredNonce := append([]byte(nil), nonceA...)
	alteredNonce[len(alteredNonce)-1] ^= 0x01
	if VerifyCommit(commit[:], alteredNonce) {
		t.Fatal("VerifyCommit returned true for altered nonce")
	}

	if VerifyCommit(commit[:31], nonceA) {
		t.Fatal("VerifyCommit accepted short commit")
	}
	if VerifyCommit(commit[:], nonceA[:31]) {
		t.Fatal("VerifyCommit accepted short nonce")
	}
	if _, err := Commit(nonceA[:31]); err == nil {
		t.Fatal("Commit accepted short nonce")
	}
}

func TestSAS(t *testing.T) {
	_, approverPub := testSigningKey(0x11)
	_, requesterPub := testSigningKey(0x22)
	requesterSeal := deterministicX25519Pub(t, 0x2a)
	attackerSeal := deterministicX25519Pub(t, 0x99)
	nonceA := bytes.Repeat([]byte{0xaa}, NonceSize)
	nonceB := bytes.Repeat([]byte{0xbb}, NonceSize)

	code, err := SAS("req_123", approverPub, requesterPub, requesterSeal, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS error = %v", err)
	}
	if !sasPattern.MatchString(code) {
		t.Fatalf("SAS = %q, want 6 digits", code)
	}
	code2, err := SAS("req_123", approverPub, requesterPub, requesterSeal, nonceA, nonceB)
	if err != nil || code != code2 {
		t.Fatalf("SAS not deterministic: %q vs %q (err=%v)", code, code2, err)
	}

	nilSealCode, err := SAS("req_123", approverPub, requesterPub, nil, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS nil sealing key error = %v", err)
	}
	emptySealCode, err := SAS("req_123", approverPub, requesterPub, []byte{}, nonceA, nonceB)
	if err != nil || emptySealCode != nilSealCode {
		t.Fatalf("SAS empty sealing key = (%q, %v), want %q", emptySealCode, err, nilSealCode)
	}
	if nilSealCode == code {
		t.Errorf("omitting requester sealing key produced identical SAS %q", code)
	}

	substitutedSeal, err := SAS("req_123", approverPub, requesterPub, attackerSeal, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS substituted sealing key error = %v", err)
	}
	if substitutedSeal == code {
		t.Errorf("substituting requester sealing key produced identical SAS %q", code)
	}

	flippedSeal := append([]byte(nil), requesterSeal...)
	flippedSeal[0] ^= 0x01
	flippedSealCode, err := SAS("req_123", approverPub, requesterPub, flippedSeal, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS bit-flipped sealing key error = %v", err)
	}
	if flippedSealCode == code {
		t.Errorf("flipping a bit in requester sealing key produced identical SAS %q", code)
	}

	swappedRequesterKeys, err := SAS("req_123", approverPub, requesterSeal, requesterPub, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS swapped requester keys error = %v", err)
	}
	if swappedRequesterKeys == code {
		t.Errorf("swapping requester signing and sealing keys produced identical SAS %q", code)
	}

	swappedKeys, err := SAS("req_123", requesterPub, approverPub, requesterSeal, nonceA, nonceB)
	if err != nil {
		t.Fatalf("SAS swapped keys error = %v", err)
	}
	if swappedKeys == code {
		t.Errorf("swapping approver and requester keys produced identical SAS %q", code)
	}
	swappedNonces, err := SAS("req_123", approverPub, requesterPub, requesterSeal, nonceB, nonceA)
	if err != nil {
		t.Fatalf("SAS swapped nonces error = %v", err)
	}
	if swappedNonces == code {
		t.Errorf("swapping nonces produced identical SAS %q", code)
	}

	if _, err := SAS("", approverPub, requesterPub, requesterSeal, nonceA, nonceB); err == nil {
		t.Error("SAS accepted empty requestID")
	}
	if _, err := SAS(string([]byte{0xff}), approverPub, requesterPub, requesterSeal, nonceA, nonceB); err == nil {
		t.Error("SAS accepted invalid UTF-8 requestID")
	}
	if _, err := SAS("req_123", approverPub[:31], requesterPub, requesterSeal, nonceA, nonceB); err == nil {
		t.Error("SAS accepted short approver key")
	}
	if _, err := SAS("req_123", approverPub, requesterPub[:31], requesterSeal, nonceA, nonceB); err == nil {
		t.Error("SAS accepted short requester signing key")
	}
	if _, err := SAS("req_123", approverPub, requesterPub, requesterSeal[:31], nonceA, nonceB); err == nil {
		t.Error("SAS accepted short requester sealing key")
	}
	if _, err := SAS("req_123", approverPub, requesterPub, append(append([]byte(nil), requesterSeal...), 0x00), nonceA, nonceB); err == nil {
		t.Error("SAS accepted oversized requester sealing key")
	}
	if _, err := SAS("req_123", approverPub, requesterPub, requesterSeal, nonceA[:31], nonceB); err == nil {
		t.Error("SAS accepted short nonceA")
	}
	if _, err := SAS("req_123", approverPub, requesterPub, requesterSeal, nonceA, nonceB[:31]); err == nil {
		t.Error("SAS accepted short nonceB")
	}
}
