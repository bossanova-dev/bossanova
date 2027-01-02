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
| `Notifications`           | The extension that puts a session's title in a push notification.                                                       |
| `Watch`                   | The Apple Watch app and the alerts it draws, installed with the iPhone app.                                             |
| `WatchFace`               | What it puts on a watch face and in the Smart Stack.                                                                    |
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

The App Store pictures and words are made by [`tools/store-screenshots`](tools/store-screenshots/README.md).

## Notifications

The phone is notified when a session on one of the person's own machines starts needing them, and once
for each question or task a chat asks after that. A session that is only ready to merge shows in the app
and on the live card, without a notification. Bosso sends it through Apple
([`pushnotify`](../bosso/internal/pushnotify/notifier.go)) and can read neither the session's title nor
what was asked. The message carries the session's id, what it needs, and the question or task still
sealed. The app keeps the titles in an app group, and the content keys in the keychain while "Answer from
the notification" is on. The extension in `Notifications` puts both in before iOS shows the notification.

iOS shows the first 256 characters of a notification, or about 16 lines, and drops the rest without a
sign. `QuestionNotice` ends a longer one with "…" and offers "Read it all" first. A command that does not
fit can only be approved in the app.

Bosso needs an Apple push key: `BOSSO_APNS_PRIVATE_KEY`, `BOSSO_APNS_KEY_ID` and
`BOSSO_APNS_TEAM_ID` in [`deploy/env.manifest`](../../deploy/env.manifest). Without the key it sends
nothing.

## Apple Watch

The watch app shows what needs the person, and they answer from it: with one of the agent's own answers,
by speaking, or by typing. It can also allow a command and merge a pull request.

The watch has no account and no keys. The iPhone app sends it a `WatchState` and does what it asks for,
through `WatchBridge`; iOS starts the iPhone app for that when it is closed. These rules live in the
bridge and in `WatchItem`:

- An answer goes only to the very question the watch showed. One that has changed gets nothing, and the
  watch says so.
- A command is allowed only once all of it has been on the screen. One too long for that, or that carries
  a warning, says to open the iPhone.
- A merge takes a second tap, and merges only the commit the watch showed.
- An answer to a task closes that task and does nothing else.
- With the iPhone out of reach, an answer in words waits and goes by itself later. A permission or a merge
  never waits.

**Speech.** The watch records and the iPhone turns it into words, on the device, with the recogniser
Dictation uses. Until the iPhone has fetched the language, the watch opens its own dictation and keyboard.

**Alerts.** watchOS draws an alert with buttons only when the watch app declares that alert's category
name, and it reads those names when the app is built. So the iPhone lends each question one of a fixed set
of names (`NoticeSlots`), and `AlertScenes` declares every one. An alert with any other name offers only
Dismiss.

`make ios-build` builds the watch app too. The `BossanovaWatch` scheme builds it alone, and `BOSS_DEMO`
in its environment opens made-up sessions on one screen, such as `list`, `question` or `reply/question`
(`Watch/Shared/WatchDemo.swift`). A simulator cannot show real speech, nor an alert passed on from an
iPhone; those need a real watch.

## Crash reports

A crash or a freeze is reported to Sentry (`BossCrash` in BossanovaKit, shared with the Mac app),
without anything from a session: the place in the code, the iPhone's model and the versions. Never add
what a person sees or types to a report. "Send crash reports" in Preferences turns it off. A build from
Xcode reports nothing unless `BOSS_CRASH_REPORTS=1` is in its environment.

## Messages that wait

A message that cannot go yet, because the agent has a prompt open, its machine is offline or the
phone is, waits in the chat and goes by itself once that clears, while the app is open. Only a failure
known to have delivered nothing waits; any other gives the words back. Waiting messages are kept in a
file iOS locks with the phone, and dropped after a week or on signing out.

## Words not sent yet

Anything typed for an agent, in a chat's reply box or on the New session, New chat, Send back and
answer sheets, is a draft until it is sent. Drafts are kept in a file iOS locks with the phone, and
dropped after a month untouched or on signing out. Other forms ask before they close with something
typed.

## Files sent and received

A message shows the files that went with it, and a tap opens them. The agent's transcript holds only
their paths on the computer, so the phone keeps its own copy of what it sent, in files iOS locks with
the phone, until the newest 300 sends or 500 MB push it out or the person signs out. A file sent from
another device shows by name only.

Other apps share files to Bossanova through `CFBundleDocumentTypes` in Info.plist. The app copies the
file in, asks which chat it is for and puts it in that chat's reply box.

## Dictation and pictures

Dictation uses Apple's on-device recogniser, which fetches the language the first time. A simulator has
no speech models; `BOSS_DEMO_SPEECH="some words"` with the preview world shows the listening bar. Each
picture on a review page has a Mark up button. `BOSS_DEMO_PROOF` names an https page to open in place of
the preview's, for trying it.

## Opens on the web instead

The trigger form and the billing portal open in Safari.
