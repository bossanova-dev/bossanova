#!/usr/bin/env bash
# make macos-release: builds Bossanova.app for the latest production release, signs it with this
# Mac's Developer ID, notarizes and staples it, and uploads it to that release on the public repo.
# Run it after "Perform Production Release" has finished.
#
# Like the other release scripts it works in the checkout that runs it: it stashes tracked changes,
# fetches production, checks out its latest release tag, builds it, and always switches back and
# restores the stash, even when a step fails.
#
# Needs: Xcode, Go, gh signed in with access to bossanova-dev/bossanova, a "Developer ID
# Application" certificate in the keychain, and notarization credentials stored once with
#   xcrun notarytool store-credentials bossanova-notary --key <.p8 file> --key-id <id> --issuer <issuer>
# (MACOS_NOTARY_PROFILE names another profile; MACOS_SIGN_IDENTITY names an identity, else the one of
# APPLE_TEAM_ID's team is used, never another team's in the same keychain).
set -euo pipefail

PUBLIC_REPO=bossanova-dev/bossanova
RELEASE_BRANCH=production
TEAM=${APPLE_TEAM_ID:-TG6HTN42C9}
NOTARY_PROFILE=${MACOS_NOTARY_PROFILE:-bossanova-notary}
ARCHES=(arm64 amd64)

fail() {
  echo "macos-release: $*" >&2
  exit 1
}

repo=$(git rev-parse --show-toplevel)
cd "$repo"

# --- Preflight: everything that can be checked before the checkout is touched. ---
[ "$(uname -s)" = Darwin ] || fail "the app builds only on macOS"
for tool in xcodebuild xcrun go gh lipo ditto node codesign spctl; do
  command -v "$tool" >/dev/null || fail "$tool is not installed"
done
gh auth status >/dev/null 2>&1 || fail "gh is not signed in (gh auth login)"

identity=${MACOS_SIGN_IDENTITY:-$(security find-identity -v -p codesigning |
  sed -n "s/.*\"\(Developer ID Application: [^\"]*($TEAM)\)\".*/\1/p" | head -1)}
[ -n "$identity" ] || fail "no \"Developer ID Application\" certificate for team $TEAM in the keychain; import the one APPLE_DEVELOPER_CERTIFICATE_P12 holds"

xcrun notarytool history --keychain-profile "$NOTARY_PROFILE" >/dev/null 2>&1 ||
  fail "no notarization credentials named $NOTARY_PROFILE; store them once with: xcrun notarytool store-credentials $NOTARY_PROFILE --key <.p8 file> --key-id <id> --issuer <issuer>"

git_dir=$(git rev-parse --git-dir)
for marker in rebase-merge rebase-apply MERGE_HEAD CHERRY_PICK_HEAD; do
  [ ! -e "$git_dir/$marker" ] || fail "a rebase, merge or cherry-pick is in progress; finish it first"
done

# --- Switch to production, and always come back. ---
original=$(git symbolic-ref -q --short HEAD || git rev-parse HEAD)
stash_message=""
work=$(mktemp -d)

restore() {
  local status=$?
  set +e
  git checkout -q "$original"
  if [ -n "$stash_message" ]; then
    # Pop our own entry by its message, never whatever happens to be on top of the shared stack.
    ref=$(git stash list --format='%gd%x09%s' | awk -F'\t' -v m="$stash_message" 'index($2, m) {print $1; exit}')
    if [ -n "$ref" ]; then
      git stash pop -q "$ref" || echo "macos-release: could not reapply $ref; it is still in git stash list" >&2
    fi
  fi
  rm -rf -- "$work"
  echo "macos-release: back on $original"
  exit "$status"
}
trap restore EXIT

if ! git diff --quiet || ! git diff --cached --quiet; then
  stash_message="macos-release auto-stash $(date +%Y%m%d%H%M%S)-$$"
  git stash push -q -m "$stash_message"
fi
git fetch -q origin "$RELEASE_BRANCH" --tags
version=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' "origin/$RELEASE_BRANCH")
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "production's latest tag $version is not a release version"
gh release view "$version" --repo "$PUBLIC_REPO" >/dev/null 2>&1 ||
  fail "$PUBLIC_REPO has no $version release yet; run this after Perform Production Release finishes"
# The tagged commit, not later commits on production (the changelog lands after the tag), and
# detached, so a production branch checked out in another worktree never blocks it.
git checkout -q --detach "$version"
echo "macos-release: building Bossanova.app $version"

# --- The bundled daemon: universal boss, bossd and plugins, built as the release workflow builds them. ---
plugins=$(sed -n 's/^ *plugins="\(bossd-plugin-[^"]*\)"$/\1/p' .github/workflows/perform-production-release.yml | head -1)
[ -n "$plugins" ] || fail "could not read the plugin list from perform-production-release.yml"
ldflags="-s -w -X github.com/recurser/bossalib/kit/buildinfo.Version=$version -X github.com/recurser/bossalib/kit/buildinfo.Commit=$(git rev-parse --short HEAD) -X github.com/recurser/bossalib/kit/buildinfo.Date=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
helpers="$work/helpers"
mkdir -p "$helpers/plugins"

universal() { # universal <output> <package>
  local slices=()
  for arch in "${ARCHES[@]}"; do
    GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$work/$(basename "$1")-$arch" "$2"
    slices+=("$work/$(basename "$1")-$arch")
  done
  lipo -create -output "$1" "${slices[@]}"
  rm -f "${slices[@]}"
}
universal "$helpers/boss" ./services/boss/cmd/boss
universal "$helpers/bossd" ./services/bossd/cmd
for plugin in $plugins; do
  universal "$helpers/$plugin" "./plugins/$plugin"
done

# --- The app, unsigned, both architectures, carrying the helpers above. ---
make -s macos-project
xcodebuild -project services/macos/Bossanova.xcodeproj -scheme Bossanova -configuration Release \
  -derivedDataPath "$work/derived" -skipMacroValidation -skipPackagePluginValidation -quiet \
  ARCHS="arm64 x86_64" ONLY_ACTIVE_ARCH=NO CODE_SIGNING_ALLOWED=NO \
  MARKETING_VERSION="${version#v}" CURRENT_PROJECT_VERSION="$(git rev-list --count HEAD)" \
  BOSS_HELPERS_DIR="$helpers" build
app="$work/derived/Build/Products/Release/Bossanova.app"
[ -x "$app/Contents/Helpers/bossd" ] || fail "the built app carries no bossd"

# --- Sign inside out. Signing rewrites the plugins, so their checksums are taken afterwards. ---
sign() { codesign --force --options runtime --timestamp --sign "$identity" "$@"; }
while IFS= read -r -d '' nested; do sign "$nested"; done < <(
  find "$app/Contents/Frameworks" \( -name '*.dylib' -o -name '*.framework' \) -print0 2>/dev/null
)
sign "$app/Contents/Helpers/boss" "$app/Contents/Helpers/bossd" "$app"/Contents/Helpers/plugins/bossd-plugin-*
node scripts/release/gen-plugin-sums.mjs "$app/Contents/Helpers/plugins"
mv "$app/Contents/Helpers/plugins/plugins.sum" "$app/Contents/Resources/plugins.sum"
sign --entitlements services/macos/App/Bossanova.entitlements "$app"
codesign --verify --deep --strict --verbose=2 "$app"

# --- Notarize, staple, and check Gatekeeper accepts it. ---
zip="$work/Bossanova-$version-macos.zip"
ditto -c -k --keepParent "$app" "$zip"
result=$(xcrun notarytool submit "$zip" --keychain-profile "$NOTARY_PROFILE" --wait --output-format json)
status=$(printf '%s' "$result" | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>console.log(JSON.parse(s).status))')
if [ "$status" != Accepted ]; then
  id=$(printf '%s' "$result" | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>console.log(JSON.parse(s).id))')
  xcrun notarytool log "$id" --keychain-profile "$NOTARY_PROFILE" >&2 || true
  fail "notarization returned $status"
fi
xcrun stapler staple "$app"
xcrun stapler validate "$app"
spctl --assess --type execute --verbose=4 "$app"
rm -f "$zip"
ditto -c -k --keepParent "$app" "$zip"

# --- Upload beside the release's other assets. ---
gh release upload "$version" "$zip" --repo "$PUBLIC_REPO" --clobber
echo "macos-release: uploaded $(basename "$zip") to https://github.com/$PUBLIC_REPO/releases/tag/$version"
