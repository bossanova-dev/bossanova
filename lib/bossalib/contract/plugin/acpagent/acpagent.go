// Package acpagent is what bossd-plugin-acp is told about the agent it runs.
package acpagent

// Agent is how to start one agent that speaks the Agent Client Protocol. It is
// kept as JSON in the agent's plugin settings, which callers of GetSettings
// can read, so a secret never belongs in Env: those go in EnvFile.
type Agent struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name,omitempty"`
	Command     string            `json:"command"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	// RegistryID and Version say which registry entry it came from, if any.
	RegistryID string `json:"registry_id,omitempty"`
	Version    string `json:"version,omitempty"`
}

// EnvFile, in the agent's state directory, holds the variables the person gave
// for it as a JSON object. Only its owner can read it.
const EnvFile = "env.json"

// Title is the agent's name as shown to a person.
func (a Agent) Title() string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	return a.Name
}
