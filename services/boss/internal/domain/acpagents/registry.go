// Package acpagents adds agents that speak the Agent Client Protocol to
// Bossanova's settings: from the protocol's public registry, or from a command
// already on the machine.
package acpagents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// BuiltIn is the agent Bossanova already offers in place of the entry, or "".
func (e Entry) BuiltIn() string { return builtIn[e.ID] }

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
	body, err := get(ctx, r.Client, url)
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

// Entry finds one agent by its id.
func (r Registry) Entry(ctx context.Context, id string) (Entry, error) {
	entries, err := r.Entries(ctx)
	if err != nil {
		return Entry{}, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.ID == id })
	if i < 0 {
		return Entry{}, fmt.Errorf("the agent registry has no agent %q", id)
	}
	return entries[i], nil
}

func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return resp.Body, nil
}

// platform is this machine in the registry's words.
func platform() string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	return runtime.GOOS + "-" + arch
}
