package acpagents

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
)

func tarball(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zipped := gzip.NewWriter(&buf)
	w := tar.NewWriter(zipped)
	for _, h := range headers {
		body := []byte("#!/bin/sh\n")
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
		}
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := w.Write(body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(w.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// serveAgent answers with a registry of one agent whose archive is body.
func serveAgent(t *testing.T, body []byte, checksum string) (Registry, Installer) {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/agent.tar.gz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/registry.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"agents": []Entry{{
			ID: "goose", Name: "Goose", Version: "1.2.3",
			Distribution: distribution{Binary: map[string]binary{platform(): {
				Archive: srv.URL + "/agent.tar.gz?signature=x", Cmd: "./bin/goose", Args: []string{"acp"}, SHA256: checksum,
			}}},
		}}})
	})
	return Registry{Client: srv.Client(), URL: srv.URL + "/registry.json"}, Installer{Client: srv.Client()}
}

func sum(body []byte) string {
	s := sha256.Sum256(body)
	return hex.EncodeToString(s[:])
}

func onlyEntry(t *testing.T, registry Registry) Entry {
	t.Helper()
	entries, err := registry.Entries(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatalf("Entries() = %v, %v", entries, err)
	}
	return entries[0]
}

func TestInstallUnpacksACheckedDownload(t *testing.T) {
	body := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	registry, installer := serveAgent(t, body, sum(body))
	entry := onlyEntry(t, registry)
	dir := t.TempDir()
	agent, err := installer.Install(t.Context(), entry, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "versions", "v1.2.3", "bin", "goose"); agent.Command != want || agent.Title() != "Goose" || agent.Args[0] != "acp" {
		t.Fatalf("installed %+v, want the command %s", agent, want)
	}
	if info, err := os.Stat(agent.Command); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("command is %v, %v", info, err)
	}
}

func TestInstallRefusesAnUnsafeDownload_Chat_AC540504(t *testing.T) {
	good := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	escaping := tarball(t, tar.Header{Name: "../../escaped", Typeflag: tar.TypeReg, Mode: 0o755})
	linked := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeSymlink, Linkname: "../../../etc/passwd"})
	// Each target stays inside when read as text, and leaves once "up" is followed.
	through := tarball(t, tar.Header{Name: "a/up", Typeflag: tar.TypeSymlink, Linkname: ".."},
		tar.Header{Name: "bin/goose", Typeflag: tar.TypeSymlink, Linkname: "../a/up/../outside"})
	beneath := tarball(t, tar.Header{Name: "a/b/up", Typeflag: tar.TypeSymlink, Linkname: "../.."},
		tar.Header{Name: "a/b/up/bin/goose", Typeflag: tar.TypeSymlink, Linkname: "../../outside"})
	for name, tc := range map[string]struct {
		body     []byte
		checksum string
		want     string
	}{
		"another checksum": {good, sum([]byte("other")), "does not match"},
		"no checksum":      {good, "", "no checksum"},
		"a path outside":   {escaping, sum(escaping), "escapes"},
		"a link outside":   {linked, sum(linked), "points outside"},
		"a link through":   {through, sum(through), "points outside"},
		"a link beneath":   {beneath, sum(beneath), "points outside"},
	} {
		t.Run(name, func(t *testing.T) {
			registry, installer := serveAgent(t, tc.body, tc.checksum)
			entry := onlyEntry(t, registry)
			dir := t.TempDir()
			if _, err := installer.Install(t.Context(), entry, filepath.Join(dir, "goose")); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Install() = %v, want an error with %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "escaped")); err == nil {
				t.Fatal("a file was written outside the agent's folder")
			}
		})
	}
}

func TestAPackagedAgentRunsAtThePinnedVersion(t *testing.T) {
	entry := Entry{ID: "gemini", Name: "Gemini CLI", Distribution: distribution{NPX: &pkg{Package: "@google/gemini-cli@1.0.0", Args: []string{"--acp"}}}}
	installer := Installer{LookPath: func(string) (string, error) { return "/usr/bin/npx", nil }}
	agent, err := installer.Install(t.Context(), entry, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := agent.Command + " " + strings.Join(agent.Args, " "); got != "npx -y @google/gemini-cli@1.0.0 --acp" {
		t.Fatalf("command = %q", got)
	}
}

func TestKiloGetsWhatItNeedsToWorkInAChat(t *testing.T) {
	in := Installer{LookPath: func(string) (string, error) { return "/bin/npx", nil }}
	e := Entry{ID: "kilo", Name: "Kilo", Distribution: distribution{NPX: &pkg{Package: "kilo@1", Env: map[string]string{"KILO_CLIENT": "theirs"}}}}
	a, err := in.Install(t.Context(), e, t.TempDir())
	if err != nil || a.Env["KILO_CLIENT"] != "theirs" || a.Env["KILO_EXPERIMENTAL_DISABLE_FILEWATCHER"] != "true" {
		t.Errorf("agent = %+v, %v", a, err)
	}
}

func TestSavedVariablesArePrivateAndAddUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "goose")
	for _, env := range []map[string]string{{"A": "1"}, {"B": "2"}} {
		if err := saveEnv(dir, env); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, acpagent.EnvFile)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != `{"A":"1","B":"2"}` {
		t.Fatalf("saved %s, %v", data, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
}
