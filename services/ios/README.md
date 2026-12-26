# Bossanova for iPhone

The native iPhone app: the web app at phone width, built natively for iOS 26. The session list with
its views, search and filters, each session's chats, terminal, review page and details, new
sessions and chats, the scheduler, trash and settings. It works through Bossanova Cloud, so it
needs a sign-in; there is no daemon on a phone.

## Layout

| Path                      | What it holds                                                                                                           |
| ------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `../../lib/bossanova-kit` | BossanovaKit, shared with the Mac app. Its `BossApp` target holds the app model and the web's colours, sizes and icons. |
| `Sources/BossMobile`      | Every screen.                                                                                                           |
| `App`                     | The `@main` shell, the asset catalog and Info.plist.                                                                    |
| `project.yml`             | The Xcode project's source. The pinned XcodeGen generates `BossanovaPhone.xcodeproj`, which is not committed.           |

Colours, sizes and icons come from the web through `Token`, `Palette`, `Scale` and `Image(web:)`.
Liquid Glass is only for what floats over content: bars, buttons and the reply box.

Every form, list and sheet is built from the parts in `Sources/BossMobile/FormParts.swift`: rows,
pickers, fields, notes, loading and error states, and the bar buttons. Add to those parts rather than
styling a row on one screen.

## Build and run

```sh
make ios-build   # generates the project and builds for the simulator
make ios-test    # runs the tests on a simulator; IOS_SIMULATOR names another one
```

`BOSS_FAKE_BACKEND=1` in the app's environment runs it against the fixed preview world, and
`BOSS_DEMO` opens that world on one screen, such as `session/s-question` or `settings/preferences`.

## Opens on the web instead

The trigger form and the billing portal open in Safari. The app sends no notifications.
