# App Store pictures and listing

Everything the App Store page is made from, except the App Store itself: the words, the pictures and
the made-up shop they show. Run it again after the app's design changes, or for a new picture size.

```sh
pnpm install --filter ./services/marketing   # once: the browser and the font are the website's
make ios-store-captures                      # on a Mac with Xcode and ffmpeg, about five minutes
make ios-store-pictures                      # anywhere, a few seconds: draws them and checks them
```

The captures go to `captures/` and the finished pictures to `out/`; git ignores both. To draw on another
computer, copy `captures/` there.

| To change                                       | Edit                                                           |
| ----------------------------------------------- | -------------------------------------------------------------- |
| The name, subtitle, keywords, description, news | `listing.mjs`                                                  |
| A headline, a colour, the order, a size         | `shots.config.mjs`                                             |
| How a picture is laid out                       | `template.mjs`                                                 |
| The sessions, chats and schedules in the app    | `lib/bossanova-kit/Sources/BossClient/StoreWorld.swift`        |
| The review page in the app                      | `review/page.json` and `review/shop.mjs`                       |
| Which screen the app opens on                   | `store/…` in `services/ios/Sources/BossMobile/PhoneRoot.swift` |
| What the watch shows                            | `services/ios/Watch/Shared/WatchDemo.swift`                    |

`capture.sh` makes its own two simulators, one at a time, and removes them. `SCREENS="list new"`,
`DARK=` and `ONLY=phone` or `ONLY=watch` take fewer. A watch simulator shows the Mac's own time.

## The look

The website's ([`DESIGN.md`](../../../marketing/DESIGN.md)): flat colour, Inter Display, one plain headline,
real captures. The whole set shares one light blue ground.

Two things join the pictures when a person swipes. Two waves in deeper tones run on from one picture
to the next, and a dotted line carries a stop on each, such as Answered or Merged.

The first three pictures show in search results, so they carry the main promises: answer, merge, see
what needs you next.

## Sending it to Apple

```sh
make ios-store-upload VERSION=1.254.0 BUILD=22489
```

It puts the words and every picture into the iPhone version that is being prepared, and makes that
version if there is none, set to go public only by hand. It needs the App Store Connect key that
`make ios-testflight` uses. `BUILD` is a build Apple has finished processing; leave it out to choose one
later. Running it again is safe.

It never sends a version for review. Do that in App Store Connect, once the reviewers' demo account can
reach its computer.
