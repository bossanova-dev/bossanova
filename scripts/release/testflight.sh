#!/usr/bin/env bash
# make ios-testflight, make macos-testflight: archives the iPhone or Mac app from this checkout and
# uploads it to TestFlight.
#
# Needs Xcode and an App Store Connect API key with the Admin role, which Apple's cloud signing
# asks for, named by:
#   ASC_API_KEY_ID      the key's ID
#   ASC_API_ISSUER_ID   the key's issuer
#   ASC_API_KEY_PATH    the .p8 file, kept outside the repository
# SENTRY_AUTH_TOKEN, an organization token, lets it send Sentry the symbols that name the functions in
# an iPhone crash report.
# APPLE_TEAM_ID overrides the team that owns dev.bossanova.ios. The version is that of the latest
# production release, the same as the downloaded Mac app's, unless MARKETING_VERSION names another.
# The build number is the commit count, so each upload must come from a later commit than the last.
#
# Xcode signs nothing here. Apple signs the export with a certificate it keeps, so this works over
# ssh, where the login keychain is locked, and never picks up another team's certificate.
set -euo pipefail

fail() {
  echo "testflight: $*" >&2
  exit 1
}

cd "$(git rev-parse --show-toplevel)"
case "${1:-}" in
  ios) project=services/ios/BossanovaPhone.xcodeproj scheme=BossanovaPhone platform=iOS ;;
  macos) project=services/macos/Bossanova.xcodeproj scheme=BossanovaTestFlight platform=macOS ;;
  *) fail "usage: testflight.sh ios|macos" ;;
esac
[ "$(uname -s)" = Darwin ] || fail "the apps build only on macOS"
for name in ASC_API_KEY_ID ASC_API_ISSUER_ID ASC_API_KEY_PATH; do
  [ -n "${!name:-}" ] || fail "$name is not set"
done
[ -r "$ASC_API_KEY_PATH" ] || fail "cannot read the API key at $ASC_API_KEY_PATH"
git diff --quiet HEAD || fail "commit your changes first, so the build number names what was built"

version=${MARKETING_VERSION:-}
if [ -z "$version" ]; then
  git fetch -q origin production --tags
  version=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' origin/production)
  version=${version#v}
fi
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "$version is not a version App Store Connect accepts"

team=${APPLE_TEAM_ID:-TG6HTN42C9}
settings=(CODE_SIGNING_ALLOWED=NO DEVELOPMENT_TEAM="$team" MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$(git rev-list --count HEAD)")
echo "testflight: archiving $version"
# A shell that names its own compiler would have Xcode build the packages with it.
unset CC CXX CPP LD CFLAGS CXXFLAGS CPPFLAGS LDFLAGS MARKETING_VERSION

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
archive="$work/Bossanova.xcarchive"

make -s "$1-project"
# The packages are public. Without netrc Xcode reads the GitHub login saved in the keychain, and that
# prompt stops the build until someone at the Mac answers it.
xcodebuild -project "$project" -scheme "$scheme" -configuration Release -destination "generic/platform=$platform" \
  -archivePath "$archive" -derivedDataPath "$work/derived" \
  -packageAuthorizationProvider netrc -skipMacroValidation -skipPackagePluginValidation -quiet "${settings[@]}" archive

# Without this build's symbols Sentry shows an iPhone crash as bare addresses, and they cannot be made
# again later, so a build whose upload did not work leaves them behind.
if [ "$1" = ios ]; then
  symbols="$archive/dSYMs"
  if [ -n "${SENTRY_AUTH_TOKEN:-}" ] && npx --yes @sentry/cli@3.8.4 --url https://de.sentry.io debug-files upload \
    --org bossanova --project bossanova-ios "$symbols"; then
    echo "testflight: Sentry has this build's symbols"
  else
    kept="$HOME/Library/Developer/Bossanova/symbols/$version-$(git rev-list --count HEAD)"
    mkdir -p "$kept"
    cp -R "$symbols/." "$kept/"
    echo "testflight: Sentry did not get this build's symbols; they are in $kept" >&2
  fi
fi

# The export keeps the entitlements it finds in the app, and an unsigned app has none.
app="$archive/Products/Applications/Bossanova.app"
if [ "$1" = macos ]; then
  codesign --force --sign - --entitlements services/macos/App/BossanovaTestFlight.entitlements "$app"
else
  # From the inside out, as signing an app seals what it holds.
  codesign --force --sign - --entitlements services/ios/Watch/Watch.entitlements \
    "$app/Watch/BossanovaWatch.app/PlugIns/BossanovaWatchFace.appex"
  codesign --force --sign - --entitlements services/ios/Watch/Watch.entitlements "$app/Watch/BossanovaWatch.app"
  codesign --force --sign - --entitlements services/ios/Notifications/Notifications.entitlements \
    "$app/PlugIns/BossanovaNotifications.appex"
  codesign --force --sign - --entitlements services/ios/LiveCard/LiveCard.entitlements \
    "$app/PlugIns/BossanovaLiveCard.appex"
  codesign --force --sign - --entitlements services/ios/App/Bossanova.entitlements "$app"
fi

cat >"$work/export.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>method</key><string>app-store-connect</string>
  <key>destination</key><string>upload</string>
  <key>signingStyle</key><string>automatic</string>
  <key>manageAppVersionAndBuildNumber</key><false/>
  <key>teamID</key><string>$team</string>
</dict></plist>
PLIST
xcodebuild -exportArchive -archivePath "$archive" -exportPath "$work/export" \
  -exportOptionsPlist "$work/export.plist" -allowProvisioningUpdates -authenticationKeyPath "$ASC_API_KEY_PATH" \
  -authenticationKeyID "$ASC_API_KEY_ID" -authenticationKeyIssuerID "$ASC_API_ISSUER_ID"
echo "testflight: uploaded; App Store Connect processes the build before testers see it"
