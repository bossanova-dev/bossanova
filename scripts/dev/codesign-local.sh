#!/bin/sh
# Signs a locally built binary with a stable code identity so macOS keychain
# "Always Allow" approvals survive rebuilds. A keychain ACL binds to the
# binary's designated requirement; an ad-hoc signature makes that the cdhash,
# which changes on every build, while identifier + certificate does not.
#
# usage: codesign-local.sh BINARY IDENTIFIER
#
# Identity: $CODESIGN_IDENTITY when set ("-" means ad-hoc, on purpose). When
# unset, the one "Apple Development:" identity in the keychain; failing that, the
# one "Developer ID Application:" identity; otherwise ad-hoc with a notice.
# Never fails the build: no-op off macOS, a signing error only warns.
set -eu

[ "$#" -eq 2 ] || { echo "usage: $0 BINARY IDENTIFIER" >&2; exit 2; }
binary=$1
identifier=$2

[ "$(uname)" = "Darwin" ] || exit 0

# Prints the hash of the single distinct identity whose name starts with $1, or
# nothing when there are none or several (renewed copies of one name are one).
pick_identity() {
  printf '%s\n' "$all_identities" | awk -v prefix="\"$1" '
    index($0, prefix) {
      name = substr($0, index($0, "\""))
      if (!(name in seen)) { seen[name] = $2; n++ }
    }
    END { if (n == 1) for (name in seen) print seen[name] }'
}

identity=${CODESIGN_IDENTITY:-}
if [ -z "$identity" ]; then
  all_identities=$(security find-identity -v -p codesigning 2>/dev/null || true)
  identity=$(pick_identity "Apple Development:")
  [ -n "$identity" ] || identity=$(pick_identity "Developer ID Application:")
  if [ -z "$identity" ]; then
    identity=-
    echo "codesign: no single stable signing identity found; signing $binary ad-hoc, so keychain approvals will not survive rebuilds. Set CODESIGN_IDENTITY in .env (see: security find-identity -v -p codesigning)." >&2
  fi
fi

if ! codesign -s "$identity" --identifier "$identifier" --force "$binary"; then
  echo "codesign: signing $binary with '$identity' failed; keeping the unsigned binary." >&2
fi
exit 0
