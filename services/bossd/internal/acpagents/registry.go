// Package acpagents adds agents that speak the Agent Client Protocol to
// this machine: from the protocol's public registry, or from a command
// already on the machine.
package acpagents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strings"
)

const (
	registryURL      = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"
	maxRegistryBytes = 16 << 20
)

// Entry is one agent in the registry.
type Entry struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description"`
	Distribution distribution `json:"distribution"`
}

type distribution struct {
	Binary map[string]binary `json:"binary"`
	NPX    *pkg              `json:"npx"`
	UVX    *pkg              `json:"uvx"`
}

type binary struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	SHA256  string            `json:"sha256"`
}

type pkg struct {
	Package string            `json:"package"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

// builtIn are the registry's entries for agents Bossanova has a plugin for,
// which does more than the protocol can.
var builtIn = map[string]string{
	"antigravity-acp": "antigravity",
	"claude-acp":      "claude",
	"codex-acp":       "codex",
	"grok-build":      "grok",
	"opencode":        "opencode",
	"opencode-v2":     "opencode",
}

// neededEnv is what an agent needs to work in a chat and its registry entry
// leaves out.
var neededEnv = map[string]map[string]string{
	"kilo": {
		// Its question tool waits forever for an answer the protocol has no way
		// to give it. As this client it does not offer that tool.
		"KILO_CLIENT": "acp",
		// It opens no session in a repository when Linux has no file watcher left.
		"KILO_EXPERIMENTAL_DISABLE_FILEWATCHER": "true",
	},
}

// agentEnv adds what the agent called id needs to env, which wins.
func agentEnv(id string, env map[string]string) map[string]string {
	needed := maps.Clone(neededEnv[id])
	if needed == nil {
		return env
	}
	maps.Copy(needed, env)
	return needed
}

// installable reports why the entry cannot be installed here, or nil.
func (e Entry) installable() error {
	b, hasBinary := e.Distribution.Binary[platform()]
	switch {
	case hasBinary && b.SHA256 != "", e.Distribution.NPX != nil, e.Distribution.UVX != nil:
		return nil
	case hasBinary:
		return errNoChecksum
	}
	return errNotForPlatform
}

// Registry reads the protocol's public registry, ordered by name.
type Registry struct {
	Client *http.Client
	// URL is the registry's address; empty means the public one.
	URL string
}

// Entries fetches the registry.
func (r Registry) Entries(ctx context.Context) ([]Entry, error) {
	url := r.URL
	if url == "" {
		url = registryURL
	}
	body, _, err := get(ctx, r.Client, url)
	if err != nil {
		return nil, fmt.Errorf("read the agent registry: %w", err)
	}
	defer func() { _ = body.Close() }()
	var doc struct {
		Agents []Entry `json:"agents"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxRegistryBytes)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("read the agent registry: %w", err)
	}
	slices.SortFunc(doc.Agents, func(a, b Entry) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return doc.Agents, nil
}

// get returns what url answers with and its size, or -1 when it doesn't say.
func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return resp.Body, resp.ContentLength, nil
}

// platform is this machine in the registry's words.
func platform() string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	return runtime.GOOS + "-" + arch
}
