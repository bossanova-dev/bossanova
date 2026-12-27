import AppKit
import BossCore
import SwiftUI

/// Measurements and colours for the native app.
///
/// The sizes marked "Things" come from Things 3.25's accessibility tree; its colours, in
/// `Palette`, are sampled from window captures, and its fonts matched by text width. The rest are
/// ours: Bossanova's one accent, #4b9df8, from DESIGN.md, and the web's status colours.
public enum Metrics {
  /// The web's sidebar: 244pt (`--panel-w-sidebar`).
  public static let sidebarWidth: CGFloat = 244
  /// Things: the sidebar's selection pill sits 13pt in from each edge, its icon 18pt in, 20pt
  /// square, and its title 4pt after the icon.
  public static let sidebarPillInset: CGFloat = 13
  public static let sidebarIconInset: CGFloat = 18
  public static let sidebarIconSize: CGFloat = 20
  /// Things: sidebar rows 24pt, with 16pt gaps between groups.
  public static let sidebarRowHeight: CGFloat = 24
  public static let sidebarGroupGap: CGFloat = 16
  /// Things: the list's title row is 44pt, followed by a 20pt spacer.
  public static let listHeaderHeight: CGFloat = 44
  public static let listHeaderSpacer: CGFloat = 20
  /// Things: to-do rows are 28pt.
  public static let listRowHeight: CGFloat = 28
  /// Things: toolbar buttons are 28pt tall.
  public static let toolbarButtonHeight: CGFloat = 28
  /// Horizontal inset of list content from the window edge.
  public static let listInset: CGFloat = 20
  public static let inspectorWidth: CGFloat = 280
  /// The session list's ideal width: at the default 1440pt window it leaves the detail room for
  /// the chat list, the transcript and the inspector side by side.
  public static let listWidth: CGFloat = 440
  /// The column a row's kind of ask takes, so titles line up (`--col-ask-kind`).
  public static let askKindWidth: CGFloat = 96
  /// The narrowest the list goes: a row keeps its title, status and age.
  public static let listMinWidth: CGFloat = 300
  /// The narrowest the window goes, showing one pane.
  public static let windowMinWidth: CGFloat = 360
  /// The board's columns and the gap between them.
  public static let boardColumnWidth: CGFloat = 272
  public static let boardGap: CGFloat = 16
  public static let corner: CGFloat = 6
  /// A conversation's reading measure: the web's chat column (`--panel-w-chat`).
  public static let chatColumnWidth: CGFloat = 821
  /// Added to the chat font's own leading to reach the web's 1.6 line height (`--lh-relaxed`):
  /// the system's 15pt line is about 18pt, and 1.6 × 15 is 24. The guidelines ask for loose
  /// leading in long passages and wide columns.
  public static let chatLineSpacing: CGFloat = 6
  /// Added to a quote's 13pt line, about 16pt, to reach the web's 23px (`--lh-lg`).
  public static let quoteLineSpacing: CGFloat = 7
  /// Between a conversation's paragraphs, the web's 16px paragraph gap.
  public static let chatBlockGap: CGFloat = Scale.sp16
  /// The window's close, minimise and zoom buttons, which a row in the title bar starts after.
  public static let trafficLightsWidth: CGFloat = 64
  /// The pane's breadcrumb row, then its row of view tabs or filters, as the web stacks them.
  public static let crumbBarHeight: CGFloat = 44
  /// The band the window's close, minimise and zoom buttons take at the top of the sidebar.
  public static let trafficLightsHeight: CGFloat = 28
  public static let tabBarHeight: CGFloat = 36
  /// The menu bar's panel: wide enough for a row's reference, title, status and age, its rows
  /// scrolling past ten.
  public static let menuBarPanelWidth: CGFloat = 480
  public static let menuBarListMaxHeight: CGFloat = 10 * Scale.hRow + 3 * (Scale.hCtlXl + 2 * Scale.sp2)
  /// The panel's room for a spinner or an empty state in place of the rows.
  public static let menuBarEmptyHeight: CGFloat = 160
}

public enum Typography {
  /// The list's title: "Needs you", a repository name.
  public static let listTitle = Font.system(size: 22, weight: .bold)
  /// Things' sidebar rows: 14pt medium, matched against its labels' widths.
  public static let sidebarRow = Font.system(size: 14, weight: .medium)
  public static let sidebarCount = Font.system(size: 14)
  public static let groupTitle = Font.system(size: 13, weight: .semibold)
  /// The top bar's breadcrumb (shared/ui/Crumb.css): the body size, medium.
  public static let crumb = Font.system(size: Scale.fsSmall, weight: .medium)
  public static let tab = Font.system(size: 13, weight: .medium)
  /// The new-session window's name field, as large as the web's.
  public static let composeTitle = Font.system(size: 22, weight: .semibold)
  /// A conversation's text, the web's `.chat-prose` (`--fs-regular`).
  public static let chat = Font.system(size: Scale.fsRegular)
  public static let chatHeading = Font.system(size: 16, weight: .semibold)
  /// Code and tool steps in a conversation, a step under the text as the web sets them.
  public static let chatMono = Font.system(size: 13, design: .monospaced)
  /// A new chat's message, as large as the web composer's.
  public static let composeMessage = Font.system(size: 18)
  /// Things' to-do rows: 14pt regular, matched against their titles' widths.
  public static let row = Font.system(size: 14)
  public static let rowSecondary = Font.system(size: 12)
  public static let pill = Font.system(size: 10, weight: .semibold)
  public static let mono = Font.system(size: 12, design: .monospaced)
}

extension Token {
  /// A token as AppKit draws it, for an AppKit view that tints its own image.
  static func appKit(_ color: Color) -> NSColor { NSColor(color) }
}

extension Palette {
  /// The terminal's ground, text and caret: `--bg`, `--text` and `--accent`, for AppKit.
  static var terminalBackground: NSColor { NSColor(Token.bg) }
  static var terminalText: NSColor { NSColor(Token.text) }
  static var terminalCaret: NSColor { NSColor(Token.accent) }
  /// The ink the menu bar's template image is drawn in. A template draws only its shape; AppKit
  /// tints it with the bar's foreground, so this black never shows.
  static let templateInk = NSColor.black.cgColor
  /// `--bg` for AppKit: the ground of every window the app opens.
  public static var windowGround: NSColor { NSColor(Token.bg) }

  /// Paints every window with `--bg` as it comes up: the main window, sheets, Settings
  /// and the menu bar's panel. A view that draws no ground of its own then shows the web's, not
  /// the system's window grey.
  @MainActor public static func paintWindowGrounds() {
    for name in [NSWindow.didBecomeKeyNotification, NSWindow.didBecomeMainNotification, NSWindow.didChangeOcclusionStateNotification] {
      Task { @MainActor in
        for await n in NotificationCenter.default.notifications(named: name) {
          // Titled windows only: the menu bar item lives in a window of its own, which must stay
          // clear like the bar's other items.
          guard let window = n.object as? NSWindow, window.styleMask.contains(.titled) else { continue }
          window.backgroundColor = windowGround
        }
      }
    }
  }
}

extension View {
  /// A link's pointing hand, so the reader sees it is clickable, as the web's links show one.
  public func linkCursor() -> some View {
    pointerStyle(.link)
  }

  /// A button that reads as a link: the link style and its pointing hand.
  public func linkButton() -> some View {
    buttonStyle(.link).pointerStyle(.link)
  }

  /// A list drawn on a web token, `--bg` unless given another, rather than the system's list
  /// ground. Every list in the app uses this.
  public func tokenList(ground: Color = Palette.content) -> some View {
    scrollContentBackground(.hidden).background(ground)
  }

  /// A sheet on the web's `--bg`, never the system's sheet ground. Every sheet in the app uses this.
  public func tokenSheet<Content: View>(isPresented: Binding<Bool>, @ViewBuilder content: @escaping () -> Content) -> some View {
    sheet(isPresented: isPresented) { content().presentationBackground(Palette.content) }
  }

  public func tokenSheet<Item: Identifiable, Content: View>(
    item: Binding<Item?>,
    onDismiss: (() -> Void)? = nil,
    @ViewBuilder content: @escaping (Item) -> Content
  ) -> some View {
    sheet(item: item, onDismiss: onDismiss) { content($0).presentationBackground(Palette.content) }
  }

  /// A grouped form drawn in the web's tokens: the pane's `--bg` behind it rather than the
  /// system's grouped ground. Every form in the app uses this, never `.formStyle(.grouped)` alone.
  public func tokenForm() -> some View {
    formStyle(.grouped)
      .scrollContentBackground(.hidden)
      .background(Palette.content)
  }
}

extension View {
  /// A primary action, drawn as the web's `.ui-btn.is-primary`: a 28pt accent pill with 12pt
  /// words in `--on-accent`. Large is the review pane's `.session-pbtn.is-primary`, 32pt with
  /// 13pt words; a full-width one spans its column.
  public func primaryButton(_ size: WebButtonSize = .regular, isFullWidth: Bool = false) -> some View {
    buttonStyle(WebButtonStyle(size: size, isFullWidth: isFullWidth))
  }

  /// An action that deletes for good, the web's `.ui-btn.is-danger`: a 28pt pill on `--red-fill`
  /// with its words in `--on-danger`.
  public func dangerButton() -> some View {
    buttonStyle(WebButtonStyle(size: .page, isFullWidth: false, isDanger: true))
  }
}

extension View {
  /// A plain action beside a primary one, the web's `.ui-btn`: 28pt words in `--text-2` that
  /// fill on hover.
  public func plainButton() -> some View { buttonStyle(PlainWebButtonStyle()) }

  /// A secondary action, the web's `.ui-btn.is-out`: an outlined pill the primary's height, so
  /// buttons that sit together share one shape.
  /// `dims` false keeps a disabled one's look, as a docked question's options that answer only
  /// in the terminal keep theirs.
  public func secondaryButton(_ size: WebButtonSize = .regular, dims: Bool = true) -> some View {
    buttonStyle(SecondaryWebButtonStyle(size: size, dims: dims))
  }
}

struct SecondaryWebButtonStyle: ButtonStyle {
  let size: WebButtonSize
  var dims = true
  func makeBody(configuration: Configuration) -> some View { SecondaryWebButtonBody(configuration: configuration, size: size, dims: dims) }
}

struct SecondaryWebButtonBody: View {
  let configuration: ButtonStyleConfiguration
  let size: WebButtonSize
  let dims: Bool
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && (isHovered || configuration.isPressed)
    let shape = RoundedRectangle(cornerRadius: size.height / 2 - 1)
    HStack(spacing: Scale.sp6) { configuration.label }
      .font(.system(size: size.fontSize, weight: .medium))
      .foregroundStyle(lit ? Token.text : Palette.body)
      .padding(.horizontal, size.inset)
      .modifier(PillHeight(size: size))
      .background(shape.fill(Token.btn))
      .overlay(shape.strokeBorder(Token.border2, lineWidth: 1))
      .contentShape(shape)
      .opacity(isEnabled || !dims ? 1 : 0.55)
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}

extension EnvironmentValues {
  /// Lets a pill's words run onto more lines, for words that are not ours to keep short.
  @Entry var pillWraps = false
}

/// One line at the button's own height, or as many as the words need where `pillWraps`.
struct PillHeight: ViewModifier {
  let size: WebButtonSize
  @Environment(\.pillWraps) var wraps

  func body(content: Content) -> some View {
    if wraps {
      content.multilineTextAlignment(.leading).padding(.vertical, Scale.sp4).frame(minHeight: size.height)
    } else {
      content.lineLimit(1).frame(height: size.height)
    }
  }
}

struct PlainWebButtonStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View { PlainWebButtonBody(configuration: configuration) }
}

struct PlainWebButtonBody: View {
  let configuration: ButtonStyleConfiguration
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && (isHovered || configuration.isPressed)
    configuration.label
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .foregroundStyle(lit ? Palette.title : Palette.body)
      .lineLimit(1)
      .padding(.horizontal, Scale.sp10)
      .frame(height: Scale.hCtl)
      .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(lit ? Token.hover : Color.clear))
      .contentShape(Rectangle())
      .opacity(isEnabled ? 1 : 0.55)
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}

public enum WebButtonSize: Sendable {
  /// 28pt with 12pt words; large is 32pt with 13pt; page is 28pt with the page's 13pt words, as a
  /// `.ui-btn` that sets no size of its own inherits them.
  case regular, large, page

  var height: CGFloat { self == .large ? Scale.hCtlLg : Scale.hCtl }
  var inset: CGFloat { self == .large ? Scale.sp12 : Scale.sp10 }
  var fontSize: CGFloat { self == .regular ? Scale.fsMini : Scale.fsSmall }
}

struct WebButtonStyle: ButtonStyle {
  let size: WebButtonSize
  let isFullWidth: Bool
  var isDanger = false

  func makeBody(configuration: Configuration) -> some View {
    WebButtonBody(configuration: configuration, size: size, isFullWidth: isFullWidth, isDanger: isDanger)
  }
}

/// The pill itself, a view of its own so it can follow the pointer.
struct WebButtonBody: View {
  let configuration: ButtonStyleConfiguration
  let size: WebButtonSize
  let isFullWidth: Bool
  var isDanger = false
  @Environment(\.isEnabled) var isEnabled
  @State var isHovered = false

  var body: some View {
    let lit = isEnabled && (isHovered || configuration.isPressed)
    // The danger pill keeps its red under the pointer, as the web's has no hover of its own.
    // A disabled one is the outlined pill faded: faded, its words on the fill can't be read.
    let ground = !isEnabled ? Token.btn : isDanger ? Token.redFill : lit ? Token.accentHover : Token.accent
    // One under half the height: a radius of exactly half leaves slivers at the ends.
    let shape = RoundedRectangle(cornerRadius: size.height / 2 - 1)
    HStack(spacing: Scale.sp6) { configuration.label }
      .font(.system(size: size.fontSize, weight: .medium))
      .foregroundStyle(!isEnabled ? Palette.body : isDanger ? Token.onDanger : Palette.onAccent)
      .padding(.horizontal, size.inset)
      .frame(maxWidth: isFullWidth ? .infinity : nil)
      .modifier(PillHeight(size: size))
      .background(shape.fill(ground).shadow(color: isDanger || !isEnabled ? .clear : Palette.cardShadow, radius: 1, y: 0.5))
      .overlay(shape.strokeBorder(isEnabled ? Color.clear : Token.border2, lineWidth: 1))
      .contentShape(shape)
      .opacity(isEnabled ? 1 : 0.55)
      .modifier(Pressed(isPressed: configuration.isPressed))
      .onHover { isHovered = $0 }
  }
}
