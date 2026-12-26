import BossCore
import SwiftUI
#if canImport(AppKit)
import AppKit
public typealias PlatformColor = NSColor
#else
import UIKit
public typealias PlatformColor = UIColor
#endif

/// The web's colour tokens (lib/ui-tokens/app.css), the only colours the app draws. Each token
/// is generated into WebTokens.generated.swift by scripts/dev/macos-web-tokens.mjs, light and
/// dark; views name one through `Palette` or `Token`, never a colour of their own, and the
/// macos-colours guard fails any that does.
public enum Token {
  public static func web(light: UInt32, lightAlpha: Double = 1, dark: UInt32, darkAlpha: Double = 1) -> Color {
    adaptive { $0.isDark ? srgb(dark, darkAlpha) : srgb(light, lightAlpha) }
  }

  static func srgb(_ v: UInt32, _ alpha: Double) -> PlatformColor {
    let (r, g, b) = (CGFloat((v >> 16) & 0xff) / 255, CGFloat((v >> 8) & 0xff) / 255, CGFloat(v & 0xff) / 255)
    #if canImport(AppKit)
    return NSColor(srgbRed: r, green: g, blue: b, alpha: alpha)
    #else
    return UIColor(red: r, green: g, blue: b, alpha: alpha)
    #endif
  }

  /// `normal`, or `strong` under Increase Contrast: text and status colours step one token up.
  static func increased(_ normal: Color, to strong: Color) -> Color {
    let (n, s) = (PlatformColor(normal), PlatformColor(strong))
    return adaptive { $0.isIncreasedContrast ? s : n }
  }

  /// What the system draws in, as a dynamic colour's provider is told it.
  struct Appearance {
    var isDark: Bool
    var isIncreasedContrast: Bool
  }

  static func adaptive(_ color: @escaping @Sendable (Appearance) -> PlatformColor) -> Color {
    #if canImport(AppKit)
    Color(nsColor: NSColor(name: nil) { a in
      switch a.bestMatch(from: [.aqua, .darkAqua, .accessibilityHighContrastAqua, .accessibilityHighContrastDarkAqua]) {
      case .darkAqua: color(Appearance(isDark: true, isIncreasedContrast: false))
      case .accessibilityHighContrastDarkAqua: color(Appearance(isDark: true, isIncreasedContrast: true))
      case .accessibilityHighContrastAqua: color(Appearance(isDark: false, isIncreasedContrast: true))
      default: color(Appearance(isDark: false, isIncreasedContrast: false))
      }
    })
    #else
    Color(uiColor: UIColor { t in
      let picked = color(Appearance(isDark: t.userInterfaceStyle == .dark, isIncreasedContrast: t.accessibilityContrast == .high))
      // An `increased` colour picks between two dynamic ones, which resolve against the same traits.
      return picked.resolvedColor(with: t)
    })
    #endif
  }
}

extension Color {
  /// `--accent`, Bossanova's #4b9df8. Used for selection and primary actions, under 10% of any view.
  public static let bossAccent = Token.accent
  /// `--p-ok`, `--p-warn` and `--p-bad`, the web's status colours, and `--link` for information.
  public static let bossSuccess = Token.increased(Token.pOk, to: Token.green)
  public static let bossWarning = Token.increased(Token.pWarn, to: Token.orange)
  public static let bossDanger = Token.increased(Token.pBad, to: Token.red)
  public static let bossInfo = Token.link
}

/// What the views paint, each a web token by its role.
public enum Palette {
  /// `--bg-sidebar`: the sidebar's ground.
  public static let sidebar = Token.bgSidebar
  /// `--bg`: the list's and the open session's ground.
  public static let content = Token.bg
  /// `--active`: the selected sidebar row, chat or session action.
  public static let selection = Token.active
  /// `--tab-on`: the view tab that is showing.
  public static let tabOn = Token.tabOn
  /// `--chip-fill` and `--chip-border`: a filter chip or the find box.
  public static let chipFill = Token.chipFill
  public static let chipBorder = Token.chipBorder
  /// `--card` and `--card-ring`: a session card, or a group of properties.
  public static let card = Token.card
  public static let cardRing = Token.cardRing
  /// `--menu` and `--menu-hover`: a floating panel's ground, and a row under the pointer.
  public static let menu = Token.menu
  public static let menuHover = Token.menuHover
  /// `--text`: titles, row titles and the breadcrumb's current place.
  public static let title = Token.text
  public static let rowText = Token.text
  /// `--text-2`: sidebar row titles and body text.
  public static let sidebarText = Token.increased(Token.text2, to: Token.text)
  public static let body = Token.increased(Token.text2, to: Token.text)
  /// `--text-3`: secondary text, counts and icons at rest.
  public static let secondary = Token.increased(Token.text3, to: Token.text2)
  public static let count = secondary
  /// `--text-4`: the faintest text: separators, placeholders, hints.
  public static let tertiary = Token.increased(Token.text4, to: Token.text3)
  /// `--chat-text-2` and `--chat-text-3`: a settings card's body and secondary text, which the
  /// web's settings groups draw a shade softer than the page's.
  public static let cardBody = Token.increased(Token.chatText2, to: Token.text)
  public static let cardSecondary = Token.increased(Token.chatText3, to: Token.chatText2)
  /// `--side-text-3`: the settings sidebar's section names and rows at rest.
  public static let sidebarSecondary = Token.increased(Token.sideText3, to: Token.sideText2)
  /// `--border-2`: the lines between panes and under headings.
  public static let hairline = Token.border2
  /// `--on-accent`: text on the accent.
  public static let onAccent = Token.onAccent
  /// The app icon's colours: the bundle icon's blue, and plain black and white, the same in either
  /// appearance; a faint edge so the white one holds its shape, and the system icon's shadow.
  public static let iconBlue = Token.web(light: 0x1A9FFF, dark: 0x1A9FFF)
  public static let iconBlack = Token.web(light: 0x000000, dark: 0x000000)
  public static let iconWhite = Token.web(light: 0xFFFFFF, dark: 0xFFFFFF)
  public static let iconEdge = Token.web(light: 0x000000, lightAlpha: 0.08, dark: 0x000000, darkAlpha: 0.08)
  public static let iconShadow = Token.web(light: 0x000000, lightAlpha: 0.25, dark: 0x000000, darkAlpha: 0.25)
  /// `--bg-elev-3` (lib/ui-tokens/index.css, which the token generator does not read): a
  /// skeleton block standing in for content that has not loaded.
  public static let skeleton = Token.web(light: 0xE6E8EE, dark: 0x1F2331)
  /// The menu bar mark's signals. The bar sits on any wallpaper and is drawn without the app's
  /// appearance, so the web's muted status colours fade there: these are the vivid system red and
  /// orange that read on any bar.
  public static let menuBarProblem = Token.web(light: 0xFF453A, dark: 0xFF453A)
  public static let menuBarQuestion = Token.web(light: 0xFF9F0A, dark: 0xFF9F0A)
  /// `--danger` and `--danger-bg` (lib/ui-tokens/index.css, which the token generator does not
  /// read): the notice a read that left part of a list out draws, as the web's danger Alert.
  public static let dangerNotice = Token.web(light: 0xC8323D, dark: 0xFF7A85)
  public static let dangerNoticeGround = Token.web(light: 0xC8323D, lightAlpha: 0.08, dark: 0xFF7A85, darkAlpha: 0.12)
  /// `--star`: a favourite's star.
  public static let star = Token.star
  /// `--accent-soft`: the accent mixed 14% (light) or 18% (dark) into nothing, which the web
  /// writes as a color-mix the token generator cannot read.
  public static let accentSoft = Token.web(light: 0x4B9DF8, lightAlpha: 0.14, dark: 0x4B9DF8, darkAlpha: 0.18)
  /// `--card-shadow`'s drop: black at 4% (light) or 30% (dark), half a point down.
  public static let cardShadow = Token.web(light: 0x000000, lightAlpha: 0.04, dark: 0x000000, darkAlpha: 0.3)
  /// `--card-hover` and `--focus-ring`: a card under the pointer, and the selected one's ring.
  public static let cardHover = Token.cardHover
  public static let focusRing = Token.focusRing
  /// `--col-head` to `--col-foot`: a board column's band, fading down it.
  public static let columnHead = Token.colHead
  public static let columnFoot = Token.colFoot
  /// `--dialog-scrim`: what dims the window under a sheet or an overlay.
  public static let scrim = Token.dialogScrim
}

extension DisplayIntent {
  public var color: Color {
    switch self {
    case .success: .bossSuccess
    case .warning: .bossWarning
    case .danger: .bossDanger
    case .info: .bossInfo
    case .muted, .unspecified: Palette.secondary
    }
  }
}

extension SessionGroup {
  /// The web's icons for the groups: Orchestrator and Needs you are its bolt, Working its spinner.
  public var icon: WebIconName {
    switch self {
    case .orchestrator, .needs: .bolt
    case .working: .spin
    case .idle: .clock
    }
  }
}

extension SessionNeed {
  public var icon: WebIconName {
    switch self {
    case .answer: .chat
    case .unblock: .x
    case .merge: .merge
    case .review: .eye
    }
  }
}

extension SessionAction {
  /// The action's web icon; BossCore names it, since it cannot see the Mac's icon set.
  public var webIcon: WebIconName { WebIconName(rawValue: icon) ?? .more }

  /// The action's icon for one session: a link action draws its provider's mark.
  public func webIcon(for s: Session) -> WebIconName { WebIconName(rawValue: icon(for: s)) ?? webIcon }
}

extension RepoMark.Tint {
  public var token: Color {
    switch self {
    case .teal: Token.markTeal
    case .sky: Token.markSky
    case .blue: Token.markBlue
    case .violet: Token.markViolet
    case .plum: Token.markPlum
    case .pink: Token.markPink
    case .slate: Token.markSlate
    }
  }
}
