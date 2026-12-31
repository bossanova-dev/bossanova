# Bossanova for Mac

The native Mac app: the web app's layout, built natively. A sidebar, the session list grouped
Needs you / Working / Idle, and each session's chats, terminal and review page, with an
inspector. Signed out, it works against this Mac's bossd over its unix socket; signed in, it
shows every machine through Bossanova Cloud.

## Layout

| Path                      | What it holds                                                                                            |
| ------------------------- | -------------------------------------------------------------------------------------------------------- |
| `../../lib/bossanova-kit` | BossanovaKit, shared with the iOS app: generated bindings, models, the backends' interface, crypto.      |
| `Sources/BossDaemon`      | The signed-out backend: Connect over bossd's socket, and the supervisor that keeps bossd running.        |
| `Sources/BossUpdate`      | The updater: finds a new version, checks its signature, swaps it in and moves the app to Applications.   |
| `Sources/BossUI`          | Every screen, the app model, Settings, the menu bar item, notifications, Spotlight.                      |
| `Sources/BossSnapshots`   | The screenshot driver: draws every native screen from a fixed world, light and dark.                     |
| `App`                     | The `@main` shell, App Intents, the asset catalog and Info.plist.                                        |
| `UITests`                 | XCUITest, driving the real app against the fixed world.                                                  |
| `project.yml`             | The Xcode project's source. The pinned XcodeGen generates `Bossanova.xcodeproj`, which is not committed. |
| `native-screens.json`     | The native screens the feature map's parity check resolves `macos:` names against.                       |

## Build and run

```sh
make build plugins   # optional: bundles boss, bossd and the plugins into the app
make macos-build     # generates the project and builds services/macos/build/…/Bossanova.app
```

`BOSS_FAKE_BACKEND=1` runs the app against the fixed preview world instead of a daemon.

`make dev` here (or `make macos-dev` from the repository root) builds and launches the app, then
rebuilds and relaunches it whenever a file under `App`, `Sources` or BossanovaKit's `Sources`
changes. Each rebuild restarts the app, so state resets. A failed build leaves the running app
alone, and the app's logs print in the terminal. `BOSS_FAKE_BACKEND=1 make dev` runs it against the
preview world. For one view at a time without a restart, use the Xcode previews in
`Sources/BossUI/Previews.swift`.

## Test

```sh
make macos-test          # BossanovaKit and the Mac layer; live tests run when bossd is up
make bossanova-kit-ios   # BossanovaKit must always build for iOS
make macos-snapshots     # every screen, light and dark, plain and Increase Contrast, into .verify-evidence/macos-snapshots
make macos-ui-test       # XCUITest; needs macOS UI automation enabled
```

The screenshots render offscreen, so they need neither Screen Recording nor Accessibility and work
with the screen locked. Offscreen drawing cannot see Liquid Glass, which the window server
composites, so screenshots draw the window as Reduce Transparency does. Nor can it see the
system's Increase Contrast setting, so the contrast renders set `drawsIncreasedContrast`, which
views that change under Increase Contrast read beside `colorSchemeContrast`.

To add a screen, add a `NativeScreen` case: the screenshot driver will not compile until it can
draw it. Then run `make macos-screens` and name the screen in its feature's `macos:` list.

## Crash reports

A crash or a freeze is reported to Sentry (`BossCrash` in BossanovaKit, shared with the iPhone app),
without anything from a session: the place in the code, the Mac's model and the versions. Never add
what a person sees or types to a report. "Send crash reports" in Preferences turns it off. A debug
build reports nothing unless `BOSS_CRASH_REPORTS=1` is in its environment, and the preview world never
does. Bundled `bossd` and `boss` have settings of their own.

## Design

The layout follows the web app: a breadcrumb row and view tabs at the top of each pane, the open
session in place of the list, and no bottom bars. The colours are the web's: `make macos-tokens`
generates `WebTokens.generated.swift` in BossanovaKit’s `BossApp` from `../../lib/ui-tokens/app.css`, and
`make macos-test` fails when the two differ. Views name a colour through `Palette` or `Token` in
`Sources/BossUI/Theme.swift`, forms through `tokenForm()` and lists through `tokenList()`; the
`macos-colours` guard in `make lint-scripts` fails any other colour. The window follows Things: no title bar, and a
flat sidebar that runs to the top edge, 244pt wide as the web's. The chat list, the details panel
and the review page's replies pane drag to resize, and remember their widths.

## Code generation

`make generate-swift` regenerates `../../lib/bossanova-kit/Sources/BossProto/gen` with the pinned
buf and the protoc plugins pinned in `../../tools/swift-protoc-plugins`.

The app draws the web's own icons, not SF Symbols. `make macos-icons` regenerates
`WebIcons.generated.swift`, also in `BossApp`, from the web's
`../web/src/shared/ui/iconParts.ts`, and `make macos-test` fails when the two differ. Only App
Shortcuts keep SF Symbols, which the system requires there.
