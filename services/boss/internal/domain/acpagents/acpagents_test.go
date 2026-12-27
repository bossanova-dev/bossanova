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
	"github.com/recurser/bossalib/kit/config"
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
				Archive: srv.URL + "/agent.tar.gz", Cmd: "./bin/goose", Args: []string{"acp"}, SHA256: checksum,
			}}},
		}}})
	})
	return Registry{Client: srv.Client(), URL: srv.URL + "/registry.json"}, Installer{Client: srv.Client()}
}

func sum(body []byte) string {
	s := sha256.Sum256(body)
	return hex.EncodeToString(s[:])
}

func TestInstallUnpacksACheckedDownload(t *testing.T) {
	body := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	registry, installer := serveAgent(t, body, sum(body))
	entry, err := registry.Entry(t.Context(), "goose")
	if err != nil {
		t.Fatal(err)
	}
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
	for name, tc := range map[string]struct {
		body     []byte
		checksum string
		want     string
	}{
		"another checksum": {good, sum([]byte("other")), "does not match"},
		"no checksum":      {good, "", "no checksum"},
		"a path outside":   {escaping, sum(escaping), "escapes"},
		"a link outside":   {linked, sum(linked), "points outside"},
	} {
		t.Run(name, func(t *testing.T) {
			registry, installer := serveAgent(t, tc.body, tc.checksum)
			entry, err := registry.Entry(t.Context(), "goose")
			if err != nil {
				t.Fatal(err)
			}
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

func TestAddKeepsAnAgentsOtherSettings(t *testing.T) {
	s := config.Settings{Plugins: []config.PluginConfig{{Name: "claude", Path: "/plugins/bossd-plugin-claude"}}}
	const plugin = "/plugins/bossd-plugin-acp"
	if err := Add(&s, acpagent.Agent{Name: "goose", Command: "goose", Version: "1"}, plugin); err != nil {
		t.Fatal(err)
	}
	s.Plugins[1].Config["model"] = "large"
	if err := Add(&s, acpagent.Agent{Name: "goose", Command: "goose", Version: "2"}, plugin); err != nil {
		t.Fatal(err)
	}
	if agents := List(s); len(agents) != 1 || agents[0].Version != "2" || s.Plugins[1].Config["model"] != "large" {
		t.Fatalf("agents = %+v, plugins = %+v", agents, s.Plugins)
	}
	if err := Add(&s, acpagent.Agent{Name: "claude", Command: "x"}, plugin); err == nil {
		t.Fatal("an added agent replaced a built-in one")
	}
	if err := Remove(&s, "goose"); err != nil || len(s.Plugins) != 1 {
		t.Fatalf("Remove() = %v, plugins = %+v", err, s.Plugins)
	}
}

func TestSavedVariablesArePrivateAndAddUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "goose")
	for _, env := range []map[string]string{{"A": "1"}, {"B": "2"}} {
		if err := SaveEnv(dir, env); err != nil {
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
