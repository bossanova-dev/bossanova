#!/bin/sh
# Stands in for Apple's xcrun on a Mac without Apple's developer tools (build-git.sh installs it beside
# the Mac app's own git). macOS's /usr/bin/git and its other developer commands are stubs that run
# "$DEVELOPER_DIR/usr/bin/xcrun <command> …", or offer to install Apple's tools when there is none, so
# this is what makes a plain `git` work, in bossd and in what the agents run.
here=${0%/*}
apples() { [ -x /Library/Developer/CommandLineTools/usr/bin/git ] || [ -e /var/db/xcode_select_link ] || [ -e /Applications/Xcode.app ]; }
case ${1:-} in
git | git-*)
  # Apple's own, once the person has installed it.
  if ! apples && [ -x "$here/$1" ]; then
    tool=$1
    shift
    exec "$here/$tool" "$@"
  fi
  ;;
--find | -find | -f)
  if ! apples && [ "${2:-}" = git ]; then
    echo "$here/git"
    exit
  fi
  ;;
esac
# Anything else goes to macOS as if this were not here.
unset DEVELOPER_DIR
case ${1:-} in
'' | -* | */*) exec /usr/bin/xcrun "$@" ;;
esac
[ -x "/usr/bin/$1" ] || exec /usr/bin/xcrun "$@"
tool=$1
shift
exec "/usr/bin/$tool" "$@"
