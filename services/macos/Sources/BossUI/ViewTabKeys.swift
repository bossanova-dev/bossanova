import BossCore
import SwiftUI

/// The view tabs' keys, as the web's (shared/ui/views/ViewTabs.tsx): v on the board or the list
/// rings the current view's tab, ← and → move the ring between the tabs, Enter opens the ringed
/// view, and Esc, ↓ or j hand the keyboard back to the board or the list. Linear has no key for
/// its view tabs, so v is ours.
extension AppModel {
  /// The bare key that moves the keyboard to the view tabs.
  public static let viewTabsKey = "v"

  /// The header's tabs in the order it draws them: the built-in views, then the saved ones by name.
  public static func viewTabs(saved: [SavedView]) -> [SidebarItem] {
    BuiltinView.allCases.map(SidebarItem.view) + saved.sortedByName(\.name).map { .saved($0.id) }
  }

  /// Rings the tab of the view on screen, or the first tab while picks or a favorite show.
  public func focusViewTabs() {
    switch sidebarSelection {
    case .view, .saved: focusedViewTab = sidebarSelection
    default: focusedViewTab = .view(BuiltinView.allCases[0])
    }
  }

  /// A tab key while a tab is ringed; false when the key is not one of the tabs'.
  public func handleViewTabKey(_ key: KeyEquivalent, saved: [SavedView]) -> Bool {
    let tabs = Self.viewTabs(saved: saved)
    guard let tab = focusedViewTab, let at = tabs.firstIndex(of: tab) else {
      focusedViewTab = nil
      return false
    }
    switch key {
    case .leftArrow: focusedViewTab = tabs[max(at - 1, 0)]
    case .rightArrow: focusedViewTab = tabs[min(at + 1, tabs.count - 1)]
    case .return:
      focusedViewTab = nil
      if case .saved(let id) = tab, let view = saved.first(where: { $0.id == id }) {
        open(view)
      } else {
        show(tab)
      }
    case .downArrow, .escape: focusedViewTab = nil
    case .upArrow: break
    default: return false
    }
    return true
  }

  /// j and k while a tab is ringed: j hands the keyboard back as ↓ does, k does nothing, as ↑.
  /// nil for every other letter, which keeps its list meaning.
  func handleViewTabLetter(_ key: String) -> Bool? {
    switch key {
    case "j":
      focusedViewTab = nil
      return true
    case "k": return true
    default: return nil
    }
  }
}
