#!/usr/bin/env bash
# sign-macos-app.sh <Bossanova.app> <darwin-binaries-dir> <certificate.p12> <password-file>
#
# Signs the app `make macos-release` built, on Linux with rcodesign (.github/workflows/sign-macos-app.yml).
# First it puts in boss, bossd and the plugins from the release's own darwin binaries, so the app runs the
# code Homebrew installs. The tmux build-tmux.sh made on the Mac stays, and is signed here.
set -euo pipefail

fail() {
  echo "sign-macos-app: $*" >&2
  exit 1
}
[ $# -eq 4 ] || fail "usage: sign-macos-app.sh <Bossanova.app> <darwin-binaries-dir> <certificate.p12> <password-file>"
app=$1 binaries=$2 p12=$3 password=$4
repo=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
[ -f "$app/Contents/Info.plist" ] || fail "$app is not an app"
[ ! -d "$app/Contents/Frameworks" ] || fail "the app carries frameworks, which this script does not sign"

for sum in "$binaries"/*.sha256; do
  (cd "$binaries" && sha256sum --check --strict --quiet "$(basename "$sum")") || fail "$sum does not match"
done
# The plugins this release shipped. main's own list may already name a newer one.
plugins=$(cd "$binaries" && for f in bossd-plugin-*-darwin-arm64; do echo "${f%-darwin-arm64}"; done)
[ "$plugins" != 'bossd-plugin-*' ] || fail "the release has no plugins"

helpers="$app/Contents/Helpers"
tmux=$(mktemp)
trap 'rm -f -- "$tmux"' EXIT
cp "$helpers/tmux" "$tmux" || fail "the app has no tmux"
rm -rf -- "$helpers"
mkdir -p "$helpers/plugins"
sign() {
  rcodesign sign --for-notarization --p12-file "$p12" --p12-password-file "$password" \
    --code-signature-flags runtime "$@"
}
universal() { # universal <output> <binary name>
  for arch in arm64 amd64; do
    [ -f "$binaries/$2-darwin-$arch" ] || fail "the release has no $2-darwin-$arch"
  done
  rcodesign macho-universal-create -o "$1" "$binaries/$2-darwin-arm64" "$binaries/$2-darwin-amd64"
  chmod 755 "$1"
  # The release signs each architecture under its own identifier, and macOS holds a bundled helper to one.
  # a.out is the one Homebrew's Apple silicon bossd has, so a Mac that switches keeps its privacy grants.
  sign --binary-identifier a.out "$1"
}
universal "$helpers/boss" boss
universal "$helpers/bossd" bossd
for plugin in $plugins; do universal "$helpers/plugins/$plugin" "$plugin"; done
cp "$tmux" "$helpers/tmux"
chmod 755 "$helpers/tmux"
sign --binary-identifier dev.bossanova.tmux "$helpers/tmux"

# Only code may sit in Helpers, so the checksums bossd checks the plugins against live in Resources.
node "$repo/scripts/release/gen-plugin-sums.mjs" "$helpers/plugins"
mv "$helpers/plugins/plugins.sum" "$app/Contents/Resources/plugins.sum"

# Signing a helper again would change its bytes and break those checksums; --shallow does not stop that.
sign --exclude 'Contents/Helpers/**' \
  --entitlements-xml-file "$repo/services/macos/App/Bossanova.entitlements" "$app"
(cd "$helpers/plugins" && sha256sum --check --strict --quiet "../../Resources/plugins.sum")
