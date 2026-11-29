package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// antigravityGlobalMCPConfigRelPath is Antigravity's host-global MCP config
// relative to the user's home directory. Verified with `agy mcp add` under a
// temporary HOME: it writes ~/.gemini/config/mcp_config.json with a top-level
// `mcpServers` object. Antigravity reads MCP servers only from this global
// file, never from a repository harness file.
const antigravityGlobalMCPConfigRelPath = ".gemini/config/mcp_config.json"

func cronAgentChoices() string {
	choices := make([]string, len(cronAgents))
	for i, a := range cronAgents {
		if a.name == cronAgentAntigravity {
			choices[i] = a.name + " (agy)"
		} else {
			choices[i] = a.name
		}
	}
	return joinOr(choices)
}

func normalizeCronAgent(raw string) (string, error) {
	agent := strings.ToLower(strings.TrimSpace(raw))
	if agent == "" {
		return "", nil
	}
	if agent == "agy" {
		return cronAgentAntigravity, nil
	}
	if _, ok := cronAgentByName(agent); ok {
		return agent, nil
	}
	return "", fmt.Errorf("--agent: unsupported agent %q (want %s)", agent, cronAgentChoices())
}

func jsonMCPServerNames(data []byte) ([]string, error) {
	var parsed struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(parsed.MCPServers))
	for name := range parsed.MCPServers {
		names = append(names, name)
	}
	return names, nil
}

func (run *cronSetupRun) checkMCPDeclaration(ctx context.Context, ref, server string) string {
	if run.res.Agent == cronAgentAntigravity {
		return run.checkGlobalAntigravityMCPDeclaration(server)
	}
	return run.checkBaseMCPDeclaration(ctx, ref, server)
}

func (run *cronSetupRun) checkGlobalAntigravityMCPDeclaration(server string) string {
	if run.resolver.home != "" {
		path := filepath.Join(run.resolver.home, filepath.FromSlash(antigravityGlobalMCPConfigRelPath))
		// #nosec G304 -- reads the host Antigravity global MCP config under the resolved home directory
		if data, err := os.ReadFile(path); err == nil {
			if names, err := jsonMCPServerNames(data); err == nil {
				want := normalizeMCPName(server)
				for _, name := range names {
					if normalizeMCPName(name) == want {
						return ""
					}
				}
			}
		}
	}
	return fmt.Sprintf(
		"declare the tracker MCP server %q in ~/%s (run `agy mcp add %s …`): Antigravity reads MCP servers only from its global config, so a repository declaration is not enough",
		server, antigravityGlobalMCPConfigRelPath, server,
	)
}
