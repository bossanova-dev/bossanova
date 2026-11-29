// Package deviceroster defines the pure, shared cryptographic contract for
// per-user Bossanova device rosters: computed device IDs, unified device
// fingerprints, canonical signed roster entries, chain verification,
// commit-and-reveal short authentication strings (SAS), and QR join payloads.
//
// This package is shared across bossd, bosso, and mirrored by the web client
// via testdata/vectors.json. It performs no I/O, reads no clock (timestamps
// are caller-supplied), and holds no mutable package-level state.
//
// Framing contract: every multi-field signed or hashed message uses a
// NUL-terminated ASCII domain separator ("<domain>\x00") followed by uint32
// big-endian length-prefixed fields so field boundaries cannot alias.
// BOS-2667 (signed commands) must reuse this same length-prefixed signing
// framing and domain-separation style.
package deviceroster
