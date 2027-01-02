#!/bin/bash
# Takes the captures the App Store pictures are made from, on a Mac with the app built for the
# simulator (make ios-build): capture.sh <review page dir> <out dir>
# It makes its own two simulators, shows no window, and removes both at the end.
set -euo pipefail
review=$(cd "$1" && pwd); mkdir -p "$2"; out=$(cd "$2" && pwd)
products=$(cd "$(dirname "$0")/../../build/Build/Products" && pwd)
phone_type=${PHONE_TYPE:-"iPhone 17 Pro Max"}; watch_type=${WATCH_TYPE:-"Apple Watch Ultra 3 (49mm)"}; port=8443
work=$(mktemp -d); phone=; watch=; server=
finish() {
  [ -z "$server" ] || kill "$server" 2>/dev/null || true
  for id in $phone $watch; do xcrun simctl delete "$id" 2>/dev/null || true; done
  rm -rf "$work"
}
trap finish EXIT

# The app opens a review page over https only, so this serves it with a certificate that only the
# simulator made here trusts.
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
  -addext extendedKeyUsage=serverAuth -keyout "$work/key.pem" -out "$work/cert.pem" 2>/dev/null
python3 - "$review" "$work" "$port" <<'P' >/dev/null 2>&1 &
import functools, http.server, ssl, sys
root, work, port = sys.argv[1:]
server = http.server.ThreadingHTTPServer(("127.0.0.1", int(port)), functools.partial(http.server.SimpleHTTPRequestHandler, directory=root))
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain(f"{work}/cert.pem", f"{work}/key.pem")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
P
server=$!

shoot() { # <simulator> <app id> <demo screen> <seconds> <file>
  SIMCTL_CHILD_BOSS_FAKE_BACKEND=1 SIMCTL_CHILD_BOSS_DEMO=$3 SIMCTL_CHILD_BOSS_DEMO_PROOF="https://localhost:$port/index.html" \
    SIMCTL_CHILD_BOSS_DEMO_PICTURE="$review/after.png" xcrun simctl launch --terminate-running-process "$1" "$2" >/dev/null
  sleep "$4"
  xcrun simctl io "$1" screenshot "$out/$5.png" >/dev/null 2>&1
  echo "$5"
}

if [ "${ONLY:-phone}" = phone ]; then
  phone=$(xcrun simctl create store-shots-phone "$phone_type")
  xcrun simctl boot "$phone"; xcrun simctl bootstatus "$phone" -b >/dev/null
  xcrun simctl keychain "$phone" add-root-cert "$work/cert.pem"
  xcrun simctl status_bar "$phone" override --time 9:41 --batteryState discharging --batteryLevel 100 --cellularBars 4 --wifiBars 3
  xcrun simctl install "$phone" "$products/Debug-iphonesimulator/Bossanova.app"
  # Without this the keyboard opens on its lesson about sliding.
  xcrun simctl spawn "$phone" defaults write com.apple.keyboard.preferences DidShowContinuousPathIntroduction -bool true
  xcrun simctl ui "$phone" appearance light
  shoot "$phone" dev.bossanova.ios store/list 9 warm-up && rm "$out/warm-up.png"
  for screen in ${SCREENS:-list question review markup new schedules}; do
    shoot "$phone" dev.bossanova.ios "store/$screen" "$([ "$screen" = review ] || [ "$screen" = markup ] && echo 7 || echo 5)" "$screen"
  done
  xcrun simctl ui "$phone" appearance dark
  for screen in ${DARK-terminal}; do shoot "$phone" dev.bossanova.ios "store/$screen" 5 "$screen-dark"; done
  xcrun simctl delete "$phone"; phone=  # one simulator at a time
fi
if [ "${ONLY:-watch}" = watch ]; then
  watch=$(xcrun simctl create store-shots-watch "$watch_type")
  xcrun simctl boot "$watch"; xcrun simctl bootstatus "$watch" -b >/dev/null
  # A watch simulator shows the Mac's own time; its status bar cannot be set.
  xcrun simctl install "$watch" "$products/Debug-watchsimulator/BossanovaWatch.app"
  for screen in question reply/question permission list merge; do
    shoot "$watch" dev.bossanova.ios.watchkitapp "$screen" 5 "watch-${screen//\//-}"
  done
fi
