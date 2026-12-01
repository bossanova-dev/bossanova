import AppKit
import SwiftUI

/// The app's icon: Bossanova's mark in one of four colourings. The Dock shows the chosen one while
/// the app runs; the bundle's own icon, the blue one, is what Finder shows.
public enum AppIcon: String, CaseIterable, Identifiable, Sendable {
  case classic, onBlack, onWhite, blackMark

  public static let key = "appIcon"

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .classic: "Blue"
    case .onBlack: "Black"
    case .onWhite: "White"
    case .blackMark: "Blue, black mark"
    }
  }

  var ground: Color {
    switch self {
    case .classic, .blackMark: Palette.iconBlue
    case .onBlack: Palette.iconBlack
    case .onWhite: Palette.iconWhite
    }
  }

  var mark: Color {
    switch self {
    case .classic: Palette.iconWhite
    case .onBlack, .onWhite: Palette.iconBlue
    case .blackMark: Palette.iconBlack
    }
  }

  /// The icon chosen on this Mac.
  public static var current: AppIcon {
    UserDefaults.standard.string(forKey: key).flatMap(AppIcon.init(rawValue:)) ?? .classic
  }

  /// Shows the icon in the Dock. The blue one is the bundle's own, so choosing it restores that.
  @MainActor public static func apply(_ icon: AppIcon) {
    NSApp.applicationIconImage = icon == .classic ? nil : image(icon, side: 512)
  }

  @MainActor static func image(_ icon: AppIcon, side: CGFloat) -> NSImage? {
    let renderer = ImageRenderer(content: AppIconArt(icon: icon, side: side))
    renderer.scale = 2
    return renderer.nsImage
  }
}

/// The icon as the bundle's is drawn: the mark on an 824-unit rounded square, inset in a 1024-unit
/// canvas, with the system icon's shadow.
struct AppIconArt: View {
  let icon: AppIcon
  let side: CGFloat

  var body: some View {
    let s = side / 1024
    let tile = RoundedRectangle(cornerRadius: 185.4 * s, style: .continuous)
    ZStack {
      tile.fill(icon.ground)
        .overlay(tile.strokeBorder(Palette.iconEdge, lineWidth: max(1, 2 * s)))
        .shadow(color: Palette.iconShadow, radius: 10 * s, y: 10 * s)
      BrandMark.letter.fill(icon.mark, style: FillStyle(eoFill: true))
    }
    .frame(width: 824 * s, height: 824 * s)
    .frame(width: side, height: side)
  }
}

/// Settings' icon picker: each icon as a tile, the chosen one ringed in the accent.
struct AppIconPicker: View {
  @AppStorage(AppIcon.key) var chosen = AppIcon.classic.rawValue

  var body: some View {
    HStack(spacing: Scale.sp12) {
      ForEach(AppIcon.allCases) { icon in
        Button {
          chosen = icon.rawValue
        } label: {
          AppIconArt(icon: icon, side: 52)
            .overlay {
              if chosen == icon.rawValue {
                RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Token.accent, lineWidth: 2).padding(1)
              }
            }
        }
        .buttonStyle(.plain)
        .help(icon.label)
        .accessibilityLabel("\(icon.label) app icon")
        .accessibilityAddTraits(chosen == icon.rawValue ? .isSelected : [])
      }
    }
    .onChange(of: chosen) { _, raw in AppIcon.apply(AppIcon(rawValue: raw) ?? .classic) }
  }
}
