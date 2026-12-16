package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func titleUserLine(text string) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":%q}}`+"\n", text)
}

func titleRenameLine(title string) string {
	return fmt.Sprintf(`{"type":"custom-title","customTitle":%q}`+"\n", title)
}

func writeTitleFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func appendTitleFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestTitleProbeServesUnchangedFileFromMemo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	base := time.Unix(1_700_000_000, 0)
	writeTitleFile(t, path, titleUserLine("first prompt"), base)

	var p titleProbe
	if got, explicit := p.title(path); got != "first prompt" || explicit {
		t.Fatalf("title = %q, %v", got, explicit)
	}

	// Same size, same mtime, different bytes: only a re-read could notice.
	writeTitleFile(t, path, titleUserLine("other prompt"), base)
	if got, _ := p.title(path); got != "first prompt" {
		t.Fatalf("unchanged file was re-read: title = %q", got)
	}
}

func TestTitleProbeParsesOnlyAppendedBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	base := time.Unix(1_700_000_000, 0)
	writeTitleFile(t, path, titleUserLine("first prompt"), base)

	var p titleProbe
	p.title(path)

	// Corrupt the already-consumed prefix at the same length, then append. A
	// full re-scan would see the corrupted prefix; a resume cannot.
	grown := titleUserLine("XXXXX prompt") + titleRenameLine("renamed later")
	writeTitleFile(t, path, grown, base.Add(time.Second))
	if got, explicit := p.title(path); got != "renamed later" || !explicit {
		t.Fatalf("title = %q, %v, want appended rename", got, explicit)
	}
	e := p.cache[path]
	if e.state.firstUserSummary != "first prompt" {
		t.Fatalf("consumed prefix was re-read: first user = %q", e.state.firstUserSummary)
	}
	if e.state.offset != int64(len(grown)) {
		t.Fatalf("offset = %d, want %d", e.state.offset, len(grown))
	}

	appendTitleFile(t, path, titleRenameLine("renamed again"), base.Add(2*time.Second))
	if got, _ := p.title(path); got != "renamed again" {
		t.Fatalf("latest rename not picked up: %q", got)
	}
}

func TestTitleProbeCompletesPartialTrailingLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	base := time.Unix(1_700_000_000, 0)
	full := titleRenameLine("half written")
	writeTitleFile(t, path, titleUserLine("first prompt")+full[:10], base)

	var p titleProbe
	if got, explicit := p.title(path); got != "first prompt" || explicit {
		t.Fatalf("partial line: title = %q, %v", got, explicit)
	}
	appendTitleFile(t, path, full[10:], base.Add(time.Second))
	if got, explicit := p.title(path); got != "half written" || !explicit {
		t.Fatalf("completed line: title = %q, %v", got, explicit)
	}
}

func TestTitleProbeRescansOnShrinkAndRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	base := time.Unix(1_700_000_000, 0)
	writeTitleFile(t, path, titleUserLine("first prompt")+titleRenameLine("old name"), base)

	var p titleProbe
	p.title(path)

	writeTitleFile(t, path, titleUserLine("new"), base.Add(time.Second))
	if got, explicit := p.title(path); got != "new" || explicit {
		t.Fatalf("after shrink: title = %q, %v", got, explicit)
	}

	// Same size, later mtime: rewritten in place.
	writeTitleFile(t, path, titleUserLine("neu"), base.Add(2*time.Second))
	if got, _ := p.title(path); got != "neu" {
		t.Fatalf("after same-size rewrite: title = %q", got)
	}
}

func TestTitleProbeMissingFileAndBound(t *testing.T) {
	dir := t.TempDir()
	var p titleProbe
	if got, explicit := p.title(filepath.Join(dir, "none.jsonl")); got != "" || explicit {
		t.Fatalf("missing file: %q, %v", got, explicit)
	}
	if len(p.cache) != 0 {
		t.Fatalf("missing file left a memo entry")
	}
	for i := 0; i < titleCacheLimit+50; i++ {
		path := filepath.Join(dir, fmt.Sprintf("%d.jsonl", i))
		writeTitleFile(t, path, titleUserLine(strings.Repeat("x", 3)), time.Unix(1_700_000_000, 0))
		p.title(path)
	}
	if len(p.cache) > titleCacheLimit {
		t.Fatalf("cache grew to %d, limit %d", len(p.cache), titleCacheLimit)
	}
}

func syntheticTranscript(t testing.TB, path string, bytesTarget int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	filler := strings.Repeat("assistant output ", 120)
	_, _ = f.WriteString(titleUserLine("benchmark prompt"))
	written := 0
	for written < bytesTarget {
		n, err := fmt.Fprintf(f, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`+"\n", filler)
		if err != nil {
			t.Fatal(err)
		}
		written += n
	}
	_, _ = f.WriteString(titleRenameLine("bench title"))
}

func BenchmarkChatTitleFullParse(b *testing.B) {
	path := filepath.Join(b.TempDir(), "t.jsonl")
	syntheticTranscript(b, path, 50<<20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parseSessionMeta(path)
	}
}

func BenchmarkChatTitleMemoized(b *testing.B) {
	path := filepath.Join(b.TempDir(), "t.jsonl")
	syntheticTranscript(b, path, 50<<20)
	var p titleProbe
	p.title(path)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.title(path)
	}
}
