# design-probe

Measures a Mac app's layout, type, colour and motion into a JSON spec, and diffs one app's spec
against another's. The native Bossanova app takes its density, spacing, type scale and timing from
a reference app this way. The numbers come from the running app, not from guesses.

The same settings always give the same JSON. The spec holds no timestamps, no counts that depend
on the user's data, and no match scores.

## How it measures

| What      | How                                                                                                                                       |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Geometry  | Frames from the accessibility tree, grouped into element kinds by the profile's rules.                                                    |
| Colours   | Pixels sampled from window captures in sRGB, with Reduce Transparency on and a fixed accent colour.                                       |
| Fonts     | Vision reads a line of text. CoreText renders it in SF Pro sizes, weights and tracking, and the closest match by pixels wins.             |
| Surfaces  | Windows, sheets, popovers and menus the profile opens: size, corner radius, background and element geometry.                              |
| Shortcuts | Every menu item's key equivalent, read through accessibility. The scripting dictionary's commands and classes come from its `.sdef`.      |
| Motion    | ScreenCaptureKit records each interaction at up to 120fps. Frame differences give the duration, and a cubic Bézier is fitted to progress. |

The tool never attaches a debugger to the measured app or injects code into it.

## Use

```sh
swift build -c release
.build/release/design-probe check
.build/release/design-probe measure --profile profiles/things3.json --out specs/things3.json
.build/release/design-probe diff --expected specs/things3.json --actual specs/bossanova.json --ignore light.colors.selectedRow
```

`check` reports whether the process has Accessibility and Screen Recording, and whether the screen
is locked. macOS grants these to the app that started the session, such as the terminal or bossd,
not to this tool.

`measure` saves the appearance, accent colour, Reduce Transparency and window frame first. It puts
them back when it finishes, fails or is interrupted. If a run is killed, `design-probe restore`
puts them back.

`tree --bundle <id>` prints the main window's accessibility tree, for writing a profile's kind
rules.

## Profiles and privacy

A profile names the app, the window frame, the views to visit, the element kinds, and the text,
colour, surface and interaction roles. A profile can declare a fixture: throwaway data it creates
before measuring and removes afterwards, so interactions such as drag-to-reorder never touch the
user's own items. The Things profile creates its fixture with a `things:///add-project` link, which
Things refuses unless Settings → General → Enable Things URLs is on; its views stay empty without it.

Run from a daemon's tmux session, as under bossd, the tool sees few apps through AppKit, so it finds
the measured app by its executable's path and opens links with `open`.

Captures and the contact sheet go to `~/Library/Caches/design-probe/runs/<bundle id>/`. They show
the measured app and its user's data, so they never go in the repository. Only the profile, the tool
and the derived spec are committed.

## Tests

```sh
swift test
```
