#!/usr/bin/env bash
# build-tmux.sh <output>: builds the tmux the Mac app carries, for Apple silicon and Intel, and puts the
# licences of what is in it at <output>-licenses.txt.
#
# Chats run in tmux, and a new Mac has none. libevent, utf8proc and jemalloc go in statically, so the
# one file needs only what macOS has. tmux asks for jemalloc because macOS calloc can return memory
# that is not zeroed. make macos-release runs this; signing happens with the rest of the app.
#
# Needs: Xcode and curl. Homebrew's formula names the same sources and checksums.
set -euo pipefail

TMUX_VERSION=3.8a
TMUX_SHA256=fabf29af2d69e2760f3d07aed912f281907290a25ec4459e31e4b8cff154d0c9
LIBEVENT_VERSION=2.1.13
LIBEVENT_SHA256=f7e9383b8c0baa81b687e5b5eecc01beefaf1b19b64151d95ed61647fe7a315c
UTF8PROC_VERSION=2.12.0
UTF8PROC_SHA256=f564011d38b2888d583d510b08e69ffa15aa117155db1b9b49ef1dfe1fa25111
JEMALLOC_VERSION=5.4.0
JEMALLOC_SHA256=200776fac271093e7c2f21edd6d62657ecd2be578d9328633f2a86bfa6ef4f1d
export MACOSX_DEPLOYMENT_TARGET=26.0

[ $# -eq 1 ] || { echo "usage: build-tmux.sh <output>" >&2; exit 1; }
[ "$(uname -s)" = Darwin ] || { echo "build-tmux: tmux for the Mac app builds only on macOS" >&2; exit 1; }
out=$1
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

fetch() { # fetch <name> <url> <sha256>
  curl -fsSL --retry 3 -o "$work/$1.tar.gz" "$2"
  echo "$3  $work/$1.tar.gz" | shasum -a 256 --check --quiet
}
fetch tmux "https://github.com/tmux/tmux/releases/download/$TMUX_VERSION/tmux-$TMUX_VERSION.tar.gz" "$TMUX_SHA256"
fetch libevent "https://github.com/libevent/libevent/releases/download/release-$LIBEVENT_VERSION-stable/libevent-$LIBEVENT_VERSION-stable.tar.gz" "$LIBEVENT_SHA256"
fetch utf8proc "https://github.com/JuliaStrings/utf8proc/archive/refs/tags/v$UTF8PROC_VERSION.tar.gz" "$UTF8PROC_SHA256"
fetch jemalloc "https://github.com/jemalloc/jemalloc/releases/download/$JEMALLOC_VERSION/jemalloc-$JEMALLOC_VERSION.tar.bz2" "$JEMALLOC_SHA256"

build() { # build <arch>
  local dir="$work/$1" prefix="$work/$1/prefix" cc
  cc="$(xcrun --find clang) -arch $1 -isysroot $(xcrun --show-sdk-path)"
  # Pages are 16 KB on Apple silicon and 4 KB on Intel, which jemalloc cannot find out across the two.
  local host="$1-apple-darwin" page=12
  [ "$1" != arm64 ] || { host=aarch64-apple-darwin page=14; }
  mkdir -p "$dir"
  for name in tmux libevent utf8proc jemalloc; do
    mkdir "$dir/$name"
    tar -xf "$work/$name.tar.gz" -C "$dir/$name" --strip-components=1
  done
  (cd "$dir/libevent" && ./configure --host="$host" --prefix="$prefix" --disable-shared --disable-openssl \
    --disable-samples --disable-libevent-regress CC="$cc" && make -j4 install)
  # A dylib beside the archive would win at link time.
  (cd "$dir/utf8proc" && make -j4 libutf8proc.a CC="$cc" &&
    cp libutf8proc.a "$prefix/lib/" && cp utf8proc.h "$prefix/include/")
  (cd "$dir/jemalloc" && ./configure --host="$host" --prefix="$prefix" --with-lg-page="$page" --disable-shared \
    --disable-cxx CC="$cc" && make -j4 build_lib_static && make install_include install_lib_static)
  # force_load, because jemalloc takes over malloc from a constructor nothing refers to. The empty PKG_CONFIG_LIBDIR keeps Homebrew's libraries out.
  (cd "$dir/tmux" && PKG_CONFIG_LIBDIR=/nonexistent ./configure --host="$host" --enable-utf8proc --enable-jemalloc CC="$cc" \
    CPPFLAGS="-I$prefix/include" LDFLAGS="-L$prefix/lib" \
    LIBEVENT_CORE_CFLAGS="-I$prefix/include" LIBEVENT_CORE_LIBS="$prefix/lib/libevent_core.a" \
    LIBUTF8PROC_CFLAGS="-I$prefix/include" LIBUTF8PROC_LIBS="$prefix/lib/libutf8proc.a" \
    JEMALLOC_CFLAGS="-I$prefix/include" JEMALLOC_LIBS="-Wl,-force_load,$prefix/lib/libjemalloc.a" \
    LIBNCURSES_CFLAGS=" " LIBNCURSES_LIBS="-lncurses" && make -j4)
}
for arch in arm64 x86_64; do
  build "$arch" >"$work/$arch.log" 2>&1 &
done
wait # Each arch says how it went in its log; lipo needs both.
for arch in arm64 x86_64; do
  [ -x "$work/$arch/tmux/tmux" ] || { tail -40 "$work/$arch.log" >&2; exit 1; }
done
lipo -create -output "$out" "$work/arm64/tmux/tmux" "$work/x86_64/tmux/tmux"
strip "$out"
for licence in tmux/COPYING libevent/LICENSE utf8proc/LICENSE.md jemalloc/COPYING; do
  printf '%s\n\n' "== ${licence%/*} =="
  cat "$work/arm64/$licence"
  echo
done >"$out-licenses.txt"

for arch in arm64 x86_64; do
  others=$(otool -arch "$arch" -L "$out" | tail -n +2 | awk '{print $1}' | grep -v '^/usr/lib/' || true)
  [ -z "$others" ] || { echo "build-tmux: tmux needs $others, which a new Mac does not have" >&2; exit 1; }
done
[ "$("$out" -V)" = "tmux $TMUX_VERSION" ] || { echo "build-tmux: the built tmux does not run" >&2; exit 1; }
