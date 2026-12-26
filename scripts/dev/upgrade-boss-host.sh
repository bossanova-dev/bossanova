#!/usr/bin/env bash
# Upgrades the released boss on one machine and restarts its daemon, then checks
# that the newest release is installed and that running chats survived.
# `make development-upgrade` sends this to each machine over SSH:
#   ssh <host> bash -l -s -- <host> < scripts/dev/upgrade-boss-host.sh
set -euo pipefail

chat_server() { tmux display-message -p '#{pid}' 2>/dev/null || true; }

main() {
  local before after mcp
  before=$(chat_server)

  # Without this, Homebrew can miss a release that came out in the last day.
  brew update --quiet
  boss upgrade --yes --no-restart
  # boss also reports success when it could not look up the newest version.
  if [ -n "$(brew outdated --quiet bossanova)" ]; then
    echo "FAILED: a newer boss is available but was not installed; run this again"
    return 1
  fi
  # Always restart: the daemon can be behind a boss that is already up to date.
  boss daemon restart --json | tee /dev/stderr | grep -Eq '"supervised": *true' ||
    { echo "FAILED: the daemon is not running under the service manager; run 'boss daemon doctor'"; return 1; }
  # Read in full first: grep -q would close the pipe while boss still writes,
  # and pipefail would then report a running server as stopped.
  mcp=$(boss mcp status)
  if grep -q '^MCP server is running' <<<"$mcp"; then boss mcp start; fi

  after=$(chat_server)
  if [ -n "$before" ] && [ "$before" != "$after" ]; then
    echo "FAILED: the restart ended the running chats"
    return 1
  fi
  boss version
  echo "done"
}

main 2>&1 </dev/null | sed "s/^/[${1:?usage: upgrade-boss-host.sh <host>}] /"
