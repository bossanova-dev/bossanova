#!/usr/bin/env bash
# build-git.sh <output-dir>: builds the git the Mac app carries, for Apple silicon and Intel.
#
#   <output-dir>/bin/                the programs, which the app keeps in Helpers and signs
#   <output-dir>/developer/usr/…     the files they need, which it keeps in Resources
#   <output-dir>/git-licenses.txt    git's licence, and where its source is
#
# Bossanova keeps every project's history in git, and a new Mac has only a stub that asks to download
# Apple's developer tools. services/macos/Sources/BossDaemon/BundledGit.swift puts the pieces together,
# and git-xcrun.sh there makes macOS's own `git` run this one. make macos-release runs this.
#
# Needs: Xcode and curl. Homebrew's formula names the same source and checksum.
set -euo pipefail

GIT_VERSION=2.98.0
GIT_SHA256=e47d8a27b093a7f1c3bb7dd0b11af9a9f187b14b62349033f45e7e3c7ad15725
GIT_URL="https://mirrors.edge.kernel.org/pub/software/scm/git/git-$GIT_VERSION.tar.xz"
export MACOSX_DEPLOYMENT_TARGET=26.0

[ $# -eq 1 ] || { echo "usage: build-git.sh <output-dir>" >&2; exit 1; }
[ "$(uname -s)" = Darwin ] || { echo "build-git: git for the Mac app builds only on macOS" >&2; exit 1; }
mkdir -p "$1/bin"
out=$(cd "$1" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
curl -fsSL --retry 3 -o "$work/git.tar.xz" "$GIT_URL"
echo "$GIT_SHA256  $work/git.tar.xz" | shasum -a 256 --check --quiet

build() { # build <arch>
  mkdir "$work/$1"
  tar -xf "$work/git.tar.xz" -C "$work/$1" --strip-components=1
  # RUNTIME_PREFIX finds its files from where it is, so it runs from any folder. The libraries are
  # macOS's own: Homebrew's and MacPorts' stay out.
  make -C "$work/$1" -j4 install DESTDIR="$work/$1-root" prefix=/usr uname_M="$1" \
    CC="$(xcrun --find clang) -arch $1 -isysroot $(xcrun --show-sdk-path)" CURL_CONFIG=/usr/bin/curl-config \
    RUNTIME_PREFIX=1 SKIP_DASHED_BUILT_INS=1 INSTALL_SYMLINKS=1 NO_INSTALL_HARDLINKS=1 \
    NO_HOMEBREW=1 NO_FINK=1 NO_DARWIN_PORTS=1 NO_GETTEXT=1 NO_PERL=1 NO_PYTHON=1 NO_TCLTK=1 NO_OPENSSL=1 \
    NO_EXPAT=1 NO_RUST=1
}
for arch in arm64 x86_64; do
  build "$arch" >"$work/$arch.log" 2>&1 &
done
wait # Each arch says how it went in its log; lipo needs both.
for arch in arm64 x86_64; do
  [ -x "$work/$arch-root/usr/libexec/git-core/git-remote-http" ] || { tail -40 "$work/$arch.log" >&2; exit 1; }
done

lipo -create -output "$out/bin/git" "$work"/{arm64,x86_64}-root/usr/bin/git
for program in git-remote-http git-sh-i18n--envsubst; do
  lipo -create -output "$out/bin/$program" "$work"/{arm64,x86_64}-root/usr/libexec/git-core/"$program"
done
strip "$out"/bin/*
# The scripts and templates. The other programs serve repositories to others, or send mail.
rm -rf -- "$out/developer"
mkdir -p "$out/developer/usr/bin" "$out/developer/usr/libexec/git-core" "$out/developer/usr/share/git-core"
cp -R "$work/arm64-root/usr/share/git-core/templates" "$out/developer/usr/share/git-core/"
(cd "$work/arm64-root/usr/libexec/git-core" && find . -type f) | while read -r file; do
  from="$work/arm64-root/usr/libexec/git-core/$file"
  [ "$(head -c 2 "$from")" = '#!' ] || [ ! -x "$from" ] || continue
  mkdir -p "$out/developer/usr/libexec/git-core/$(dirname "$file")"
  cp "$from" "$out/developer/usr/libexec/git-core/$file"
done
cp "$here/git-xcrun.sh" "$out/developer/usr/bin/xcrun"
chmod 755 "$out/developer/usr/bin/xcrun"
{
  printf '%s\n\n' "git $GIT_VERSION, unchanged. Its source is at $GIT_URL"
  cat "$work/arm64/COPYING"
} >"$out/git-licenses.txt"

for file in "$out"/bin/*; do
  for arch in arm64 x86_64; do
    others=$(otool -arch "$arch" -L "$file" | tail -n +2 | awk '{print $1}' | grep -v -e '^/usr/lib/' -e '^/System/' || true)
    [ -z "$others" ] || { echo "build-git: $file needs $others, which a new Mac does not have" >&2; exit 1; }
  done
done
[ "$("$out/bin/git" version)" = "git version $GIT_VERSION" ] || { echo "build-git: the built git does not run" >&2; exit 1; }
