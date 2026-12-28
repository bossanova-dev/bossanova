//go:build darwin

package daemonlife

import "path/filepath"

// serviceEnvPath builds the PATH for BOTH LaunchAgents — bossd and the MCP
// server. One helper, because the two diverging was the bug: launchd never
// sources an interactive shell config, so a nodenv/nvm/asdf toolchain or a
// native `claude` in ~/.local/bin was invisible to bossd while the MCP agent
// could see it, and every `node`-based cron gate exited 127 (BOS-880).
//
// The baseline includes the agent-runner shim directories (~/.nodenv/shims and
// ~/.local/bin), which the Homebrew launchd PATH omits, and /usr/sbin and
// /sbin, where macOS keeps lsof. daemon_path_extra prepends to it; it can
// never remove a baseline entry. Last comes the directory the Mac app puts its
// own tmux in, so one the operator installed is the one that runs.
func serviceEnvPath() string {
	entries := []string{"/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin", "/opt/homebrew/bin"}
	if home, err := userHomeDir(); err == nil {
		entries = append([]string{
			filepath.Join(home, ".nodenv", "shims"),
			filepath.Join(home, ".local", "bin"),
		}, entries...)
		entries = append(entries, filepath.Join(home, "Library", "Application Support", "bossanova", "bin"))
	}
	return joinServicePath(pathExtras(serviceEnvSettings()), entries)
}
