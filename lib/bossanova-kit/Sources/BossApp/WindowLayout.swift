import BossCore
import CoreGraphics

/// How the main window arranges its panes at a width. The breakpoints are the web app's: its
/// sidebar folds into a drawer at 860px (services/web/src/app/frame/AppFrame.css) and it lays out
/// for a phone at 640px (`PHONE_QUERY` in services/web/src/shared/lib/media.ts).
public enum WindowLayout: Equatable, Sendable {
  /// The sidebar, the session list and the open session side by side.
  case wide
  /// The list and the open session; the sidebar folds away until the toolbar shows it.
  case medium
  /// One pane: the list, or the open session with a way back to the list.
  case compact

  /// At or below this width the sidebar folds away.
  public static let sidebarFoldWidth: CGFloat = 860
  /// At or below this width the window shows one pane.
  public static let onePaneWidth: CGFloat = 640

  public init(width: CGFloat) {
    if width > Self.sidebarFoldWidth {
      self = .wide
    } else if width > Self.onePaneWidth {
      self = .medium
    } else {
      self = .compact
    }
  }

  /// One pane has no room for the board's columns, so it shows the list, as the web does on a phone.
  public func shown(_ layout: SessionsLayout) -> SessionsLayout {
    self == .compact ? .list : layout
  }
}
