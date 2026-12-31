#!/usr/bin/env bash
# make macos-release: builds Bossanova.app for the latest production release, has GitHub sign and
# notarize it, checks Gatekeeper accepts it, and publishes it. Run it on any Mac after "Perform
# Production Release" has finished.
#
# This Mac only builds. The certificate stays in GitHub's secrets: the app goes to a draft release, and
# .github/workflows/sign-macos-app.yml, on a Linux runner, adds the release's own boss, bossd and
# plugins, signs it and returns it. The result goes to two places on the public repository:
#   the version's release       Bossanova-<version>-macos.zip
#   the fixed "mac" release     Bossanova.zip, the download link that never changes, and latest.json,
#                               which tells installed apps there is an update (services/macos/Sources/BossUpdate)
#
# What's new in the app comes from services/macos/whats-new.md, when that changed since the last
# version published.
#
# Like the other release scripts it works in the checkout that runs it: it stashes tracked changes,
# fetches production, checks out its latest release tag, builds it, and always switches back and
# restores the stash, even when a step fails.
#
# Needs: Xcode, and gh signed in with write access to both repositories. SENTRY_AUTH_TOKEN, an
# organization token, lets it send Sentry the app's symbols (sentry-symbols.sh).
set -euo pipefail

PRIVATE_REPO=recurser/bossanova
PUBLIC_REPO=bossanova-dev/bossanova
RELEASE_BRANCH=production
TEAM=TG6HTN42C9
DOWNLOAD_TAG=mac

fail() {
  echo "macos-release: $*" >&2
  exit 1
}

repo=$(git rev-parse --show-toplevel)
cd "$repo"

# --- Preflight: everything that can be checked before the checkout is touched. ---
[ "$(uname -s)" = Darwin ] || fail "the app builds only on macOS"
for tool in xcodebuild xcrun gh ditto shasum codesign spctl jq curl make; do
  command -v "$tool" >/dev/null || fail "$tool is not installed"
done
gh auth status >/dev/null 2>&1 || fail "gh is not signed in (gh auth login)"

git_dir=$(git rev-parse --git-dir)
for marker in rebase-merge rebase-apply MERGE_HEAD CHERRY_PICK_HEAD; do
  [ ! -e "$git_dir/$marker" ] || fail "a rebase, merge or cherry-pick is in progress; finish it first"
done

# --- Switch to production, and always come back. ---
original=$(git symbolic-ref -q --short HEAD || git rev-parse HEAD)
stash_message=""
work=$(mktemp -d)
build=""

restore() {
  local status=$?
  set +e
  [ -z "$build" ] || gh release delete "$build" --repo "$PRIVATE_REPO" --yes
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
"$repo/scripts/release/build-tmux.sh" "$work/tmux"
"$repo/scripts/release/build-git.sh" "$work/git"

# --- Build the app for both architectures, with neither a signature nor the daemon. ---
make -s macos-project
xcodebuild -project services/macos/Bossanova.xcodeproj -scheme Bossanova -configuration Release \
  -derivedDataPath "$work/derived" -skipMacroValidation -skipPackagePluginValidation -quiet \
  ARCHS="arm64 x86_64" ONLY_ACTIVE_ARCH=NO CODE_SIGNING_ALLOWED=NO \
  MARKETING_VERSION="${version#v}" CURRENT_PROJECT_VERSION="$(git rev-list --count HEAD)" \
  BOSS_HELPERS_DIR="$work/none" build
# Signing leaves the identity Sentry finds the symbols by as it is.
scripts/release/sentry-symbols.sh bossanova-macos "$work/derived/Build/Products/Release" "${version#v}-$(git rev-list --count HEAD)"
contents="$work/derived/Build/Products/Release/Bossanova.app/Contents"
mkdir -p "$contents/Helpers"
cp "$work/tmux" "$work"/git/bin/* "$contents/Helpers/"
cp -R "$work/git/developer" "$contents/Resources/developer"
cp "$work/tmux-licenses.txt" "$work/git/git-licenses.txt" "$contents/Resources/"
ditto -c -k --norsrc --keepParent "$work/derived/Build/Products/Release/Bossanova.app" "$work/unsigned.zip"

# --- Sign and notarize it on GitHub. ---
build="macos-app-$version-$(date +%Y%m%d%H%M%S)"
gh release create "$build" "$work/unsigned.zip" --repo "$PRIVATE_REPO" --draft \
  --title "Mac app $version, waiting to be signed" --notes "make macos-release deletes this when it ends."
gh workflow run sign-macos-app.yml --repo "$PRIVATE_REPO" --ref main -f version="$version" -f build="$build" \
  -f sha256="$(shasum -a 256 "$work/unsigned.zip" | cut -d' ' -f1)"
run=""
for _ in $(seq 1 30); do
  run=$(gh run list --repo "$PRIVATE_REPO" --workflow sign-macos-app.yml --limit 10 --json databaseId,displayTitle \
    --jq ".[] | select(.displayTitle | contains(\"$build\")) | .databaseId" | head -1)
  [ -z "$run" ] || break
  sleep 2
done
[ -n "$run" ] || fail "GitHub started no Sign Mac App run"
echo "macos-release: signing at https://github.com/$PRIVATE_REPO/actions/runs/$run"
gh run watch "$run" --repo "$PRIVATE_REPO" --interval 15 --exit-status >/dev/null ||
  fail "signing failed; see gh run view $run --log-failed"
gh run download "$run" --repo "$PRIVATE_REPO" --name macos-app-signed --dir "$work/signed"

# --- Check on a real Mac what people will download. ---
zip="$work/Bossanova.zip"
mv "$work/signed/Bossanova.zip" "$zip"
ditto -x -k "$zip" "$work/check"
app="$work/check/Bossanova.app"
codesign --verify --deep --strict --all-architectures --verbose=2 "$app"
for code in "$app" "$app"/Contents/Frameworks/* "$app"/Contents/Helpers/boss "$app"/Contents/Helpers/bossd "$app"/Contents/Helpers/tmux "$app"/Contents/Helpers/git* "$app"/Contents/Helpers/plugins/*; do
  # Read it all before matching: grep -q closing the pipe early would fail codesign under pipefail.
  details=$(codesign -dvv "$code" 2>&1)
  grep -q "^TeamIdentifier=$TEAM$" <<<"$details" || fail "${code#"$work/check/"} is not signed by team $TEAM"
done
xcrun stapler validate "$app"
spctl --assess --type execute --verbose=4 "$app"
[ "$("$app/Contents/Helpers/boss" version | cut -d' ' -f2)" = "$version" ] || fail "the bundled boss is not $version"
(cd "$app/Contents/Helpers/plugins" && shasum -a 256 --check --strict --quiet ../../Resources/plugins.sum)

# --- Publish it. ---
cp "$zip" "$work/Bossanova-$version-macos.zip"
gh release upload "$version" "$work/Bossanova-$version-macos.zip" --repo "$PUBLIC_REPO" --clobber
gh release view "$DOWNLOAD_TAG" --repo "$PUBLIC_REPO" >/dev/null 2>&1 ||
  gh release create "$DOWNLOAD_TAG" --repo "$PUBLIC_REPO" --latest=false --title "Bossanova for Mac" --notes ""
# What installed apps read. It names the version's own zip, whose bytes never change, and goes up last,
# so an app never hears of a download that is not there yet.
gh release download "$DOWNLOAD_TAG" --repo "$PUBLIC_REPO" --pattern latest.json --dir "$work/last" 2>/dev/null || true
last=$(jq -r '.version // empty' "$work/last/latest.json" 2>/dev/null || true)
notes=services/macos/whats-new.md
if [ -n "$last" ] && [ "v$last" != "$version" ] && git diff --quiet "v$last" "$version" -- "$notes" 2>/dev/null; then
  echo "macos-release: $notes has not changed since $last, so the app shows no notes" >&2
  notes=/dev/null
fi
sed -n 's/^- //p' "$notes" | jq -R . | jq -s \
  --arg version "${version#v}" \
  --arg url "https://github.com/$PUBLIC_REPO/releases/download/$version/Bossanova-$version-macos.zip" \
  --argjson size "$(stat -f %z "$zip")" \
  --arg sha256 "$(shasum -a 256 "$zip" | cut -d' ' -f1)" \
  --arg system "$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$app/Contents/Info.plist")" \
  '{version: $version, url: $url, size: $size, sha256: $sha256, minimumSystem: $system, notes: .}' >"$work/latest.json"
# --clobber takes the old file away before the new one is up, and GitHub remembers the missing file
# for a minute more, so the download link was dead for minutes. The new one goes up under another
# name and then takes the old one's place.
replace_asset() { # file name
  local ids old new
  mkdir -p "$work/next" && cp "$1" "$work/next/next-$2"
  gh release upload "$DOWNLOAD_TAG" "$work/next/next-$2" --repo "$PUBLIC_REPO" --clobber
  ids=$(gh api "repos/$PUBLIC_REPO/releases/tags/$DOWNLOAD_TAG" -q '.assets[] | "\(.name) \(.id)"')
  old=$(awk -v n="$2" '$1 == n { print $2 }' <<<"$ids")
  new=$(awk -v n="next-$2" '$1 == n { print $2 }' <<<"$ids")
  [ -z "$old" ] || gh api -X DELETE "repos/$PUBLIC_REPO/releases/assets/$old"
  gh api -X PATCH "repos/$PUBLIC_REPO/releases/assets/$new" -f name="$2" >/dev/null
}
replace_asset "$zip" Bossanova.zip
replace_asset "$work/latest.json" latest.json
gh release edit "$DOWNLOAD_TAG" --repo "$PUBLIC_REPO" --latest=false \
  --notes "The newest Bossanova for Mac, now $version. Needs macOS 26 or later." >/dev/null
echo "macos-release: published $version at https://github.com/$PUBLIC_REPO/releases/download/$DOWNLOAD_TAG/Bossanova.zip"
