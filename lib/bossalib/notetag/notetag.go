// Package notetag normalizes note tags and derives keyed tag hashes for
// sealed organization notes.
package notetag

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/models"
)

const (
	// Purpose binds the HKDF subkey derived by contentkey.KeyedHash to
	// organization note tag hashing.
	Purpose = "organization-note-tag v1"

	// HashHexLen is the byte length of a lowercase hex-encoded SHA-256 tag hash.
	HashHexLen = 64
)

var (
	// ErrInvalidTag is returned when a tag is blank, exceeds NoteMaxTagLength,
	// or a tag set exceeds NoteMaxTags.
	ErrInvalidTag = errors.New("invalid note tag")

	// ErrInvalidTagHash is returned when a tag hash is malformed or a tag-hash
	// set exceeds NoteMaxTags.
	ErrInvalidTagHash = errors.New("invalid note tag hash")
)

// NormalizeTag trims whitespace and lowercases raw, rejecting blank tags or
// tags whose normalized UTF-8 byte length exceeds models.NoteMaxTagLength.
func NormalizeTag(raw string) (string, error) {
	tag := strings.ToLower(strings.TrimSpace(raw))
	if tag == "" {
		return "", fmt.Errorf("%w: tag must not be empty", ErrInvalidTag)
	}
	if len(tag) > models.NoteMaxTagLength {
		return "", fmt.Errorf("%w: tag %q exceeds %d bytes", ErrInvalidTag, tag, models.NoteMaxTagLength)
	}
	return tag, nil
}

// Normalize trims, lowercases, deduplicates, and sorts tags ascending.
// Blank entries, tags exceeding models.NoteMaxTagLength bytes, and sets of
// more than models.NoteMaxTags distinct tags return ErrInvalidTag.
func Normalize(tags []string) ([]string, error) {
	return normalize(tags, false)
}

// NormalizeFilter trims, lowercases, skips blank entries, deduplicates, and
// sorts query tags ascending. Tags exceeding models.NoteMaxTagLength bytes or
// sets of more than models.NoteMaxTags distinct tags return ErrInvalidTag.
func NormalizeFilter(tags []string) ([]string, error) {
	return normalize(tags, true)
}

func normalize(tags []string, skipBlank bool) ([]string, error) {
	result := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, raw := range tags {
		if skipBlank && strings.TrimSpace(raw) == "" {
			continue
		}
		tag, err := NormalizeTag(raw)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		result = append(result, tag)
	}
	if len(result) > models.NoteMaxTags {
		return nil, fmt.Errorf("%w: %d tags exceeds the limit of %d", ErrInvalidTag, len(result), models.NoteMaxTags)
	}
	slices.Sort(result)
	return result, nil
}

// Hash normalizes rawTag and returns its purpose-bound keyed hash under key.
func Hash(key []byte, rawTag string) (string, error) {
	normalized, err := NormalizeTag(rawTag)
	if err != nil {
		return "", err
	}
	return contentkey.KeyedHash(key, Purpose, normalized)
}

// HashAll normalizes tags for writing, hashes each with key, and returns
// sorted unique lowercase hex hashes.
func HashAll(key []byte, tags []string) ([]string, error) {
	normalized, err := Normalize(tags)
	if err != nil {
		return nil, err
	}
	return hashNormalized(key, normalized)
}

// HashFilter normalizes query tags (skipping blanks), hashes each with key,
// and returns sorted unique lowercase hex hashes.
func HashFilter(key []byte, tags []string) ([]string, error) {
	normalized, err := NormalizeFilter(tags)
	if err != nil {
		return nil, err
	}
	return hashNormalized(key, normalized)
}

func hashNormalized(key []byte, normalized []string) ([]string, error) {
	if len(key) != contentkey.KeySize {
		return nil, fmt.Errorf("notetag: invalid key length %d, want %d", len(key), contentkey.KeySize)
	}
	out := make([]string, 0, len(normalized))
	for _, tag := range normalized {
		h, err := contentkey.KeyedHash(key, Purpose, tag)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// IsValidHash reports whether s is a 64-character lowercase hexadecimal digest.
func IsValidHash(s string) bool {
	if len(s) != HashHexLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// NormalizeHashes trims and lowercases tag hashes, deduplicates them, and
// sorts ascending. When filter is true, blank entries are skipped; otherwise a
// blank entry returns ErrInvalidTagHash. Any non-blank entry that fails
// IsValidHash or a set of more than models.NoteMaxTags distinct hashes returns
// ErrInvalidTagHash.
func NormalizeHashes(hashes []string, filter bool) ([]string, error) {
	result := make([]string, 0, len(hashes))
	seen := make(map[string]struct{}, len(hashes))
	for _, raw := range hashes {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h == "" && filter {
			continue
		}
		if !IsValidHash(h) {
			return nil, fmt.Errorf("%w: must be %d lowercase hex characters", ErrInvalidTagHash, HashHexLen)
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		result = append(result, h)
	}
	if len(result) > models.NoteMaxTags {
		return nil, fmt.Errorf("%w: %d tag hashes exceeds the limit of %d", ErrInvalidTagHash, len(result), models.NoteMaxTags)
	}
	slices.Sort(result)
	return result, nil
}
