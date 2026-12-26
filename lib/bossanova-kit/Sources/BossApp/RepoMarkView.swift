import BossCore
import SwiftUI

/// A repository's mark (services/web/src/shared/ui/RepoMark.css): a small square in its colour
/// holding its icon, never a circle, so it cannot be read as a state. It always sits beside the
/// repository's name, so VoiceOver skips it.
public struct RepoMarkView: View {
  let mark: RepoMark

  public init(mark: RepoMark) { self.mark = mark }

  public var body: some View {
    Image(web: mark.icon.webIcon, size: Scale.iconXs)
      .foregroundStyle(Token.markInk)
      .frame(width: Scale.iconMd, height: Scale.iconMd)
      .background(RoundedRectangle(cornerRadius: Scale.r2xs).fill(mark.color.token))
      .accessibilityHidden(true)
  }
}

extension RepoMark.Tint {
  public var label: String { rawValue.capitalized }
}

extension RepoMark.Icon {
  public var webIcon: WebIconName {
    switch self {
    case .bolt: .bolt
    case .sparkle: .sparkle
    case .layers: .layers
    case .terminal: .terminal
    case .bookmark: .bookmark
    case .key: .key
    case .card: .card
    case .tag: .tag
    case .repo: .repo
    case .chat: .chat
    case .computer: .computer
    case .members: .members
    }
  }

  /// What a person calls it, as the web's repository settings do.
  public var label: String {
    switch self {
    case .repo: "Folder"
    case .members: "People"
    default: rawValue.capitalized
    }
  }
}
