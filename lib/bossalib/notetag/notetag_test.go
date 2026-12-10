package notetag

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/models"
)

func testKey(fill byte) []byte {
	return bytes.Repeat([]byte{fill}, contentkey.KeySize)
}

func sequentialKey() []byte {
	key := make([]byte, contentkey.KeySize)
	for i := range key {
		key[i] = byte(i)
	}
	return key
}

func distinctTags(n int) []string {
	tags := make([]string, n)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%02d", i)
	}
	return tags
}

func distinctHashes(n int) []string {
	hashes := make([]string, n)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%064x", i+1)
	}
	return hashes
}

func TestNormalizeTag(t *testing.T) {
	exactMax := strings.Repeat("a", models.NoteMaxTagLength)
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "plain", raw: "tech-debt", want: "tech-debt"},
		{name: "trims whitespace", raw: "  \t spaced \n ", want: "spaced"},
		{name: "lowercases ascii", raw: "Tech-Debt", want: "tech-debt"},
		{name: "lowercases unicode", raw: "  ÉCLAIR  ", want: "éclair"},
		{name: "exact max byte length", raw: exactMax, want: exactMax},
		{name: "trimmed fits max length", raw: "  " + exactMax + "  ", want: exactMax},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeTag(tc.raw)
			if err != nil {
				t.Fatalf("NormalizeTag(%q) error = %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeTag(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "whitespace only", raw: " \t\n "},
		{name: "oversize ascii", raw: strings.Repeat("t", models.NoteMaxTagLength+1)},
		{name: "oversize multibyte utf8", raw: strings.Repeat("é", models.NoteMaxTagLength/2+1)},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if _, err := NormalizeTag(tc.raw); !errors.Is(err, ErrInvalidTag) {
				t.Fatalf("NormalizeTag(%q) err = %v, want ErrInvalidTag", tc.raw, err)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	if got, err := Normalize(nil); err != nil || len(got) != 0 {
		t.Fatalf("Normalize(nil) = %v, %v; want empty, nil", got, err)
	}
	if got, err := Normalize([]string{}); err != nil || len(got) != 0 {
		t.Fatalf("Normalize(empty) = %v, %v; want empty, nil", got, err)
	}

	got, err := Normalize([]string{" Z ", "Tech-Debt", "tech-debt", "  ÉCLAIR  ", "alpha"})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	want := []string{"alpha", "tech-debt", "z", "éclair"}
	if !slices.Equal(got, want) {
		t.Errorf("Normalize = %v, want %v", got, want)
	}

	exact, err := Normalize(distinctTags(models.NoteMaxTags))
	if err != nil || len(exact) != models.NoteMaxTags {
		t.Fatalf("Normalize(max) = %d, %v; want %d, nil", len(exact), err, models.NoteMaxTags)
	}

	repeated := make([]string, models.NoteMaxTags+10)
	for i := range repeated {
		if i%2 == 0 {
			repeated[i] = "Same-Tag"
		} else {
			repeated[i] = "  same-tag  "
		}
	}
	deduped, err := Normalize(repeated)
	if err != nil || !slices.Equal(deduped, []string{"same-tag"}) {
		t.Fatalf("Normalize(repeated) = %v, %v; want [same-tag], nil", deduped, err)
	}

	invalid := []struct {
		name string
		tags []string
	}{
		{name: "blank entry", tags: []string{"ok", "  "}},
		{name: "oversize entry", tags: []string{strings.Repeat("x", models.NoteMaxTagLength+1)}},
		{name: "too many distinct tags", tags: distinctTags(models.NoteMaxTags + 1)},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Normalize(tc.tags); !errors.Is(err, ErrInvalidTag) {
				t.Fatalf("Normalize(%s) err = %v, want ErrInvalidTag", tc.name, err)
			}
		})
	}
}

func TestNormalizeFilter(t *testing.T) {
	if got, err := NormalizeFilter(nil); err != nil || len(got) != 0 {
		t.Fatalf("NormalizeFilter(nil) = %v, %v; want empty, nil", got, err)
	}
	if got, err := NormalizeFilter([]string{"", "  ", "\t"}); err != nil || len(got) != 0 {
		t.Fatalf("NormalizeFilter(blanks) = %v, %v; want empty, nil", got, err)
	}

	got, err := NormalizeFilter([]string{"", " Tech-Debt ", "tech-debt", "\t", "CRON"})
	if err != nil {
		t.Fatalf("NormalizeFilter: %v", err)
	}
	want := []string{"cron", "tech-debt"}
	if !slices.Equal(got, want) {
		t.Errorf("NormalizeFilter = %v, want %v", got, want)
	}

	invalid := []struct {
		name string
		tags []string
	}{
		{name: "oversize entry", tags: []string{"", strings.Repeat("x", models.NoteMaxTagLength+1)}},
		{name: "too many distinct tags", tags: append([]string{" "}, distinctTags(models.NoteMaxTags+1)...)},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NormalizeFilter(tc.tags); !errors.Is(err, ErrInvalidTag) {
				t.Fatalf("NormalizeFilter(%s) err = %v, want ErrInvalidTag", tc.name, err)
			}
		})
	}
}

func TestHashVectors(t *testing.T) {
	key69 := testKey(0x69)
	keySeq := sequentialKey()

	vectors := []struct {
		name       string
		key        []byte
		raw        string
		normalized string
		wantHash   string
	}{
		{
			name:       "key69/tech-debt-canonical",
			key:        key69,
			raw:        "tech-debt",
			normalized: "tech-debt",
			wantHash:   "369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821",
		},
		{
			name:       "key69/tech-debt-case-and-space",
			key:        key69,
			raw:        "  Tech-Debt \t",
			normalized: "tech-debt",
			wantHash:   "369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821",
		},
		{
			name:       "key69/cron",
			key:        key69,
			raw:        "CRON",
			normalized: "cron",
			wantHash:   "8ccef05a9027d24f22dbcfdfd523971cb6792f1130d4ac7be47769a99052ec8e",
		},
		{
			name:       "key69/unicode",
			key:        key69,
			raw:        "  ÉCLAIR  ",
			normalized: "éclair",
			wantHash:   "413d814c022274bed35ff6bf906861408fdec3923cdbc23481596799c2985e09",
		},
		{
			name:       "key69/seen",
			key:        key69,
			raw:        "seen",
			normalized: "seen",
			wantHash:   "d6e419de1ca9a7bbc6f2961a1203d207452aedcd9342fc358d9598a94b914fec",
		},
		{
			name:       "keySeq/tech-debt",
			key:        keySeq,
			raw:        "tech-debt",
			normalized: "tech-debt",
			wantHash:   "792205a133f26891410d98438d43f1facc273056dd5b72730c392c7a62adad15",
		},
		{
			name:       "keySeq/unicode",
			key:        keySeq,
			raw:        "Éclair",
			normalized: "éclair",
			wantHash:   "2c78510161370f67be643705497791f8a28c5d492b47cbe17db9a2fe4ddd04b7",
		},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Hash(tc.key, tc.raw)
			if err != nil {
				t.Fatalf("Hash(%q): %v", tc.raw, err)
			}
			if got != tc.wantHash {
				t.Errorf("Hash(%q) = %q, want %q", tc.raw, got, tc.wantHash)
			}
			if !IsValidHash(got) {
				t.Errorf("IsValidHash(%q) = false, want true", got)
			}
			direct, err := contentkey.KeyedHash(tc.key, Purpose, tc.normalized)
			if err != nil {
				t.Fatalf("contentkey.KeyedHash: %v", err)
			}
			if got != direct {
				t.Errorf("Hash(%q) = %q differs from contentkey.KeyedHash(%q) = %q", tc.raw, got, tc.normalized, direct)
			}
		})
	}

	t.Run("invalid tag", func(t *testing.T) {
		if _, err := Hash(key69, "  "); !errors.Is(err, ErrInvalidTag) {
			t.Fatalf("Hash(blank) err = %v, want ErrInvalidTag", err)
		}
		if _, err := Hash(key69, strings.Repeat("a", models.NoteMaxTagLength+1)); !errors.Is(err, ErrInvalidTag) {
			t.Fatalf("Hash(oversize) err = %v, want ErrInvalidTag", err)
		}
	})

	t.Run("invalid key", func(t *testing.T) {
		for _, badKey := range [][]byte{nil, {}, make([]byte, contentkey.KeySize-1), make([]byte, contentkey.KeySize+1)} {
			if _, err := Hash(badKey, "cron"); err == nil {
				t.Fatalf("Hash(key len %d) succeeded, want error", len(badKey))
			}
		}
	})
}

func TestHashAllAndHashFilter(t *testing.T) {
	key69 := testKey(0x69)

	wantSorted := []string{
		"369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821",
		"413d814c022274bed35ff6bf906861408fdec3923cdbc23481596799c2985e09",
		"8ccef05a9027d24f22dbcfdfd523971cb6792f1130d4ac7be47769a99052ec8e",
	}

	gotAll, err := HashAll(key69, []string{"CRON", "  Tech-Debt ", "tech-debt", "ÉCLAIR"})
	if err != nil {
		t.Fatalf("HashAll: %v", err)
	}
	if !slices.Equal(gotAll, wantSorted) {
		t.Errorf("HashAll = %v, want %v", gotAll, wantSorted)
	}

	gotFilter, err := HashFilter(key69, []string{"", "CRON", "   ", "Tech-Debt", "  ÉCLAIR  ", "cron"})
	if err != nil {
		t.Fatalf("HashFilter: %v", err)
	}
	if !slices.Equal(gotFilter, wantSorted) {
		t.Errorf("HashFilter = %v, want %v", gotFilter, wantSorted)
	}

	if empty, err := HashAll(key69, nil); err != nil || len(empty) != 0 {
		t.Fatalf("HashAll(nil) = %v, %v; want empty, nil", empty, err)
	}
	if empty, err := HashFilter(key69, []string{"", "  "}); err != nil || len(empty) != 0 {
		t.Fatalf("HashFilter(blanks) = %v, %v; want empty, nil", empty, err)
	}

	if _, err := HashAll(key69, []string{"ok", "  "}); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("HashAll(blank) err = %v, want ErrInvalidTag", err)
	}
	if _, err := HashAll(key69, distinctTags(models.NoteMaxTags+1)); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("HashAll(too many) err = %v, want ErrInvalidTag", err)
	}
	if _, err := HashFilter(key69, []string{strings.Repeat("x", models.NoteMaxTagLength+1)}); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("HashFilter(oversize) err = %v, want ErrInvalidTag", err)
	}
	if _, err := HashFilter(key69, distinctTags(models.NoteMaxTags+1)); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("HashFilter(too many) err = %v, want ErrInvalidTag", err)
	}
	if _, err := HashAll([]byte("short"), nil); err == nil {
		t.Fatal("HashAll(short key, nil) succeeded, want error")
	}
	if _, err := HashFilter([]byte("short"), nil); err == nil {
		t.Fatal("HashFilter(short key, nil) succeeded, want error")
	}
}

func TestIsValidHash(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if !IsValidHash(valid) {
		t.Fatalf("IsValidHash(%q) = false, want true", valid)
	}

	invalid := []struct {
		name string
		s    string
	}{
		{name: "empty", s: ""},
		{name: "too short", s: valid[:HashHexLen-1]},
		{name: "too long", s: valid + "0"},
		{name: "uppercase hex", s: strings.ToUpper(valid)},
		{name: "single uppercase char", s: "A" + valid[1:]},
		{name: "non-hex letter g", s: "g" + valid[1:]},
		{name: "whitespace", s: " " + valid[1:]},
		{name: "hyphen", s: "-" + valid[1:]},
		{name: "non-ascii", s: "é" + valid[2:]},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if IsValidHash(tc.s) {
				t.Errorf("IsValidHash(%q) = true, want false", tc.s)
			}
		})
	}
}

func TestNormalizeHashes(t *testing.T) {
	h1 := "369eff0889bfc6c6886065d0c3f4ca70b8c5c6eeb6c1a2d2e701dc0ece9fb821"
	h2 := "8ccef05a9027d24f22dbcfdfd523971cb6792f1130d4ac7be47769a99052ec8e"

	gotWrite, err := NormalizeHashes([]string{"  " + strings.ToUpper(h2) + "  ", h1, strings.ToUpper(h1)}, false)
	if err != nil {
		t.Fatalf("NormalizeHashes(write): %v", err)
	}
	if !slices.Equal(gotWrite, []string{h1, h2}) {
		t.Errorf("NormalizeHashes(write) = %v, want [%s %s]", gotWrite, h1, h2)
	}

	gotFilter, err := NormalizeHashes([]string{"", "  ", strings.ToUpper(h2), h1, "\t"}, true)
	if err != nil {
		t.Fatalf("NormalizeHashes(filter): %v", err)
	}
	if !slices.Equal(gotFilter, []string{h1, h2}) {
		t.Errorf("NormalizeHashes(filter) = %v, want [%s %s]", gotFilter, h1, h2)
	}

	if empty, err := NormalizeHashes([]string{"", "  "}, true); err != nil || len(empty) != 0 {
		t.Fatalf("NormalizeHashes(blanks, filter=true) = %v, %v; want empty, nil", empty, err)
	}

	exact, err := NormalizeHashes(distinctHashes(models.NoteMaxTags), false)
	if err != nil || len(exact) != models.NoteMaxTags {
		t.Fatalf("NormalizeHashes(max) = %d, %v; want %d, nil", len(exact), err, models.NoteMaxTags)
	}
	repeated := make([]string, models.NoteMaxTags+5)
	for i := range repeated {
		if i%2 == 0 {
			repeated[i] = strings.ToUpper(h1)
		} else {
			repeated[i] = " " + h1 + " "
		}
	}
	deduped, err := NormalizeHashes(repeated, false)
	if err != nil || !slices.Equal(deduped, []string{h1}) {
		t.Fatalf("NormalizeHashes(repeated) = %v, %v; want [%s], nil", deduped, err, h1)
	}

	invalid := []struct {
		name   string
		hashes []string
		filter bool
	}{
		{name: "blank on write", hashes: []string{h1, "  "}, filter: false},
		{name: "bad length on write", hashes: []string{"abcd"}, filter: false},
		{name: "bad length on filter", hashes: []string{"", "abcd"}, filter: true},
		{name: "non-hex on write", hashes: []string{"g" + h1[1:]}, filter: false},
		{name: "non-hex on filter", hashes: []string{"g" + h1[1:]}, filter: true},
		{name: "too many on write", hashes: distinctHashes(models.NoteMaxTags + 1), filter: false},
		{name: "too many on filter", hashes: append([]string{""}, distinctHashes(models.NoteMaxTags+1)...), filter: true},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NormalizeHashes(tc.hashes, tc.filter); !errors.Is(err, ErrInvalidTagHash) {
				t.Fatalf("NormalizeHashes(%s) err = %v, want ErrInvalidTagHash", tc.name, err)
			}
		})
	}
}

func TestSealedNoteSizeConstants(t *testing.T) {
	if models.NoteMaxSealedCiphertextBytes != models.NoteMaxBodyBytes+4*1024 {
		t.Errorf("NoteMaxSealedCiphertextBytes = %d, want %d", models.NoteMaxSealedCiphertextBytes, models.NoteMaxBodyBytes+4*1024)
	}
	if models.NoteMaxSealedBodyBytes != models.NoteMaxSealedCiphertextBytes+1024 {
		t.Errorf("NoteMaxSealedBodyBytes = %d, want %d", models.NoteMaxSealedBodyBytes, models.NoteMaxSealedCiphertextBytes+1024)
	}
}
