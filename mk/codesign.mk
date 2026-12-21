# Signs a local macOS build with a stable identity so keychain "Always Allow"
# approvals persist across rebuilds. Usage in a recipe:
#   @$(CODESIGN_LOCAL) path/to/binary com.bossanova.name
# CODESIGN_IDENTITY (env or .env) picks the identity; unset auto-picks the one
# Apple Development / Developer ID identity, else ad-hoc. Never fails a build,
# and is a no-op off macOS. See scripts/dev/codesign-local.sh.
CODESIGN_LOCAL_SCRIPT := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../scripts/dev/codesign-local.sh)
CODESIGN_LOCAL = CODESIGN_IDENTITY='$(CODESIGN_IDENTITY)' $(CODESIGN_LOCAL_SCRIPT)
