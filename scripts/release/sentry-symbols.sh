#!/usr/bin/env bash
# sentry-symbols.sh <Sentry project> <folder with dSYMs> <build's name>
#
# Sends Sentry the symbols that name the functions in a build's crash reports. Without them it shows a
# crash as bare addresses, and they cannot be made again later, so a build whose upload did not work
# leaves them on this Mac, and the release goes on.
#
# SENTRY_AUTH_TOKEN   an organization token
set -euo pipefail

[ $# -eq 3 ] || { echo "usage: sentry-symbols.sh <Sentry project> <folder with dSYMs> <build's name>" >&2; exit 1; }
project=$1 symbols=$2 build=$3
[ -n "$(find "$symbols" -maxdepth 1 -name '*.dSYM' -print -quit)" ] || { echo "sentry-symbols: $symbols holds no symbols" >&2; exit 1; }

if [ -n "${SENTRY_AUTH_TOKEN:-}" ] && npx --yes @sentry/cli@3.8.4 --url https://de.sentry.io debug-files upload \
  --org bossanova --project "$project" --type dsym "$symbols"; then
  echo "sentry-symbols: Sentry has the symbols of $build"
else
  kept="$HOME/Library/Developer/Bossanova/symbols/$project-$build"
  mkdir -p "$kept"
  cp -R "$symbols"/*.dSYM "$kept/"
  echo "sentry-symbols: Sentry did not get the symbols of $build; they are in $kept" >&2
fi
