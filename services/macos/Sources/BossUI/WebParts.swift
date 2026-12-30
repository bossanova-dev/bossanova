import AppKit
import BossCore
import SwiftUI

// The web's shared parts (services/web/src/shared/ui), drawn to its measurements (`Scale`) in its
// colours (`Token`, `Palette`). Screens build from these rather than styling their own.

extension EnvironmentValues {
  /// On a row under the pointer or the keys, whose fill a grey pill would otherwise vanish into.
  @Entry var isOnHighlight = false
}

/// The web's small status pill (shared/ui/StatusPill.tsx, `is-small`): 18pt, 11pt semibold, a
/// leading glyph read off the label ("✓ merge") or a spinner, and the label with a capital first
/// letter, on its intent's tint.
struct StatusPill: View {
  @Environment(\.isOnHighlight) var isOnHighlight
  let text: String
  let intent: DisplayIntent
  var spinner = false

  init(text: String, intent: DisplayIntent, spinner: Bool = false) {
    self.text = text
    self.intent = intent
    self.spinner = spinner
  }

  init(status: SessionStatus) {
    self.init(text: status.text, intent: status.intent, spinner: status.spinner)
  }

  /// The label's leading glyph, as the web reads it off ("? question" → "?", "question").
  static func split(_ text: String) -> (glyph: String?, label: String) {
    let glyphs: Set<Character> = ["?", "x", "X", "✓", "⨯", "×", "✕", "✗"]
    if let first = text.first, glyphs.contains(first), text.dropFirst().first == " " {
      let glyph = first == "x" || first == "X" || first == "⨯" || first == "✕" || first == "✗" ? "×" : String(first)
      return (glyph, String(text.dropFirst(2)))
    }
    return (nil, text)
  }

  var colors: (text: Color, fill: Color) {
    switch intent {
    case .success: (Token.pOk, Token.pOk.opacity(0.12))
    case .warning: (Token.pWarn, Token.pWarn.opacity(0.11))
    case .danger: (Token.pBad, Token.pBad.opacity(0.12))
    case .info: (Token.link, Palette.accentSoft)
    case .muted, .unspecified: (Palette.body, isOnHighlight ? Token.ctl : Palette.selection)
    }
  }

  var body: some View {
    if !text.isEmpty {
      let parts = Self.split(text)
      HStack(spacing: Scale.sp4) {
        if spinner {
          SpinningIcon(name: .spin, size: Scale.iconXs, color: colors.text)
        } else if let glyph = parts.glyph {
          Text(glyph).font(.system(size: Scale.fsMini, weight: .semibold))
        }
        Text(parts.label.prefix(1).uppercased() + parts.label.dropFirst())
          .font(.system(size: Scale.fsMicro, weight: .semibold))
          .tracking(Scale.fsMicro * 0.01)
          .lineLimit(1)
      }
      .foregroundStyle(colors.text)
      .padding(.horizontal, Scale.sp7)
      .frame(height: 18)
      .background(Capsule().fill(colors.fill))
      .fixedSize()
    }
  }
}

/// One of a card's or row's chips (features/sessions/components/SessionChips.css): a 24pt pill
/// outlined in `--chip-border`, its words in `--text-3`.
struct SessionChip<Content: View>: View {
  var isMono = false
  @ViewBuilder let content: Content

  var body: some View {
    HStack(spacing: Scale.sp6) { content }
      .font(isMono ? .system(size: Scale.fsMicro, design: .monospaced) : .system(size: Scale.fsMini))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp8)
      .frame(height: Scale.hCtlSm)
      // One under half the height: a radius of exactly half leaves slivers at the ends.
      .overlay(RoundedRectangle(cornerRadius: Scale.hCtlSm / 2 - 1).strokeBorder(Palette.chipBorder, lineWidth: 1))
      .fixedSize()
  }
}

/// A session's chips as the web's SessionChips shows them: labels, the PR's size, the ticket, the
/// chat count from two chats up, and "No review page" where a review or merge lacks one.
struct SessionChips: View {
  let session: Session
  let properties: [RowProperty]

  var body: some View {
    if properties.contains(.labels) {
      ForEach(session.labels) { label in
        SessionChip {
          Circle().fill(Color(hex: label.color) ?? Palette.secondary).frame(width: Scale.icon2xs, height: Scale.icon2xs)
          Text(label.name).foregroundStyle(Palette.body)
        }
      }
    }
    if properties.contains(.size), session.prNumber != nil {
      SessionChip(isMono: true) {
        Text("+\(session.prAddedLines.formatted(.number))").foregroundStyle(Token.green)
        Text("−\(session.prDeletedLines.formatted(.number))").foregroundStyle(Token.red)
      }
    }
    if properties.contains(.ticket), let ticket = session.trackerID {
      SessionChip { IDValue(value: ticket) }
    }
    if properties.contains(.chats), let n = session.chatCount, n >= 2 {
      SessionChip {
        Image(web: .chat, size: Scale.iconMd).foregroundStyle(Palette.title)
        Text("\(n)")
      }
      .help((session.workingChatCount ?? 0) > 0 ? "\(n) chats, \(session.workingChatCount ?? 0) working" : "\(n) chats")
    }
    if let builder = session.prBuilder, !builder.name.isEmpty {
      SessionChip {
        Image(web: .chat, size: Scale.iconMd)
        Text(builder.name).truncationMode(.tail).frame(maxWidth: 220, alignment: .leading).fixedSize()
      }
      .help("Built in \(builder.name)")
    } else if session.isOpenedOutside {
      SessionChip { Text("Opened outside Bossanova") }
    }
    if session.lacksProofPage {
      SessionChip {
        Image(web: .proof, size: Scale.iconMd)
        Text("No review page")
      }
      .foregroundStyle(Token.orange)
    }
  }
}

/// The main panel's 44pt top bar (app/frame/FrameHeader.css): the breadcrumb from 18pt in, the
/// page's buttons at the right, over a hairline.
struct FrameHeader<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    HStack(spacing: Scale.sp8) { content }
      .font(Typography.crumb)
      .foregroundStyle(Palette.body)
      .padding(.leading, Scale.sp18)
      .padding(.trailing, Scale.sp8)
      .frame(height: Scale.hBar)
      .overlay(alignment: .bottom) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
  }
}

/// The breadcrumb's link back to its parent (shared/ui/Crumb.css `.frame-crumb-root`), which
/// fills on hover, then the `›` before the page's own name. A page with no header of its own
/// leads with its icon in `--crumb-icon`.
struct CrumbRoot: View {
  let title: String
  var icon: WebIconName?
  let action: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        if let icon { Image(web: icon, size: Scale.iconLg).foregroundStyle(Token.crumbIcon) }
        Text(title)
      }
        .foregroundStyle(isHovered ? Palette.title : Palette.body)
        .padding(.leading, Scale.sp4)
        .padding(.trailing, Scale.sp5)
        .frame(height: Scale.hCtlSm)
        .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(isHovered ? Token.hover : Color.clear))
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .padding(.leading, -Scale.sp4)
    .padding(.trailing, -Scale.sp5)
    .onHover { isHovered = $0 }
    .linkCursor()
    .fixedSize()
  }
}

/// A key as the shortcuts dialog draws it (ShortcutsDialog.css `.ui-kb`): micro text in the faint
/// text colour, in a box of the menu's border.
struct KeyChip: View {
  let key: String

  var body: some View {
    Text(verbatim: key)
      .font(.system(size: Scale.fsMicro))
      .foregroundStyle(Palette.secondary)
      .lineLimit(1)
      .frame(minHeight: Scale.lhMd)
      .padding(.horizontal, Scale.sp5)
      .overlay(RoundedRectangle(cornerRadius: Scale.rXs).strokeBorder(Token.menuBorder, lineWidth: 1))
      .fixedSize()
  }
}

struct CrumbSeparator: View {
  var body: some View { Text(verbatim: "›").foregroundStyle(Palette.secondary) }
}

/// A view tab (shared/ui/views/ViewTabs.css `.ui-tab`): a 28pt pill, raised on `--btn` with its
/// ring and drop while off, sunk on `--tab-on` while it is the one showing.
struct WebTab<Label: View>: View {
  let isOn: Bool
  /// The tab a view being named shows until it is created (`.ui-tab.is-new`): dashed, no ground.
  var isDashed = false
  /// The keyboard is on the tab: the ring a highlighted card wears (SessionBoard's card).
  var isFocused = false
  let action: () -> Void
  @ViewBuilder let label: Label
  @State var isHovered = false
  @Environment(\.colorScheme) var colorScheme

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp6) { label }
        .font(.system(size: Scale.fsMini, weight: .medium))
        .foregroundStyle(isDashed ? Palette.secondary : isOn ? Palette.title : isHovered ? Palette.body : Palette.secondary)
        .lineLimit(1)
        .padding(.horizontal, Scale.sp10)
        .frame(height: Scale.hCtl)
        .background {
          // One under half the height: a radius of exactly half leaves slivers at the ends.
          let shape = RoundedRectangle(cornerRadius: Scale.hCtl / 2 - 1)
          if isDashed {
            shape.strokeBorder(Token.border3, style: StrokeStyle(lineWidth: 1, dash: [3, 3]))
          } else {
            shape
              .fill(isOn ? Palette.tabOn : isHovered ? Token.hover : Token.btn)
              .shadow(color: isOn ? .clear : Palette.cardShadow, radius: colorScheme == .dark ? 1 : 1.5, y: 0.5)
              .overlay(shape.strokeBorder(isHovered && !isOn ? Token.ringStrong : Token.ring, lineWidth: 0.5))
          }
          if isFocused { RoundedRectangle(cornerRadius: Scale.hCtl / 2 - 1).strokeBorder(Palette.focusRing, lineWidth: 1) }
        }
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .accessibilityAddTraits(isOn ? .isSelected : [])
    .fixedSize()
  }
}

/// The header's labelled button (app/frame/FrameHeader.css `.frame-hd-btn`), such as New
/// session: a 28pt pill with no ground until the pointer is over it.
struct HeaderButton: View {
  let title: String
  let icon: WebIconName
  let action: () -> Void
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && isHovered
    Button(action: action) {
      HStack(spacing: Scale.sp6) {
        Image(web: icon, size: Scale.iconMd)
        Text(title)
      }
      .font(.system(size: Scale.fsMini, weight: .medium))
      .foregroundStyle(lit ? Palette.body : Palette.secondary)
      .padding(.leading, Scale.sp8)
      .padding(.trailing, Scale.sp10)
      .frame(height: Scale.hCtl)
      .background(RoundedRectangle(cornerRadius: Scale.hCtl / 2 - 1).fill(lit ? Token.hover : Color.clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .opacity(isEnabled ? 1 : 0.45)
    .onHover { isHovered = $0 }
    .fixedSize()
  }
}

/// A machine value in the ID font, then its copy button (shared/ui/IdValue.tsx), which shows under
/// the pointer. The value's context menu and its accessibility action copy it too.
struct IDValue: View {
  let value: String
  /// What shows, when it shortens the value: a head commit's seven characters.
  var display: String?
  /// Where the value opens, when it is a link (IdValue's `href`).
  var opens: URL?
  /// Takes the surrounding font rather than the ID font, as the breadcrumb's reference does.
  var usesSurroundingFont = false
  /// Where a click on the value leads in the app, when it leads somewhere, and the words for it.
  var action: (() -> Void)?
  var actionHelp = ""
  @State var isHovered = false
  @State private var tick = CopyTick()
  var isCopied: Bool { tick.isCopied }

  /// The button takes no room until it shows, so the value widens under the pointer.
  var isButtonShown: Bool { isHovered || isCopied }

  var body: some View {
    HStack(spacing: 0) {
      if let opens {
        Button { NSWorkspace.shared.open(opens) } label: { shown }.buttonStyle(.plain).linkCursor().help(opens.absoluteString)
      } else if let action {
        Button(action: action) { shown }.buttonStyle(.plain).linkCursor().help(actionHelp)
      } else {
        shown
      }
      if isButtonShown {
        Button(action: copy) {
          Image(web: isCopied ? .check : .copy, size: Scale.iconSm)
            .frame(width: Scale.iconLg, height: Scale.iconLg)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(Palette.secondary)
        .padding(.leading, Scale.sp4)
        .help("Copy \(value)")
        .accessibilityLabel("Copy \(value)")
        .transition(.opacity)
      }
    }
    .animation(.snappy(duration: 0.15), value: isButtonShown)
    .onHover { isHovered = $0 }
    .contextMenu { Button("Copy") { copy() } }
    .accessibilityAction(named: "Copy \(value)", copy)
  }

  @ViewBuilder var shown: some View {
    let text = Text(display ?? value).lineLimit(1).truncationMode(.tail)
    if usesSurroundingFont { text } else { text.font(.system(size: Scale.fsMicro, design: .monospaced)) }
  }

  func copy() { tick.copy(value) }
}
