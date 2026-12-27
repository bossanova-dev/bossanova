import AppKit
import BossApp
import Foundation

/// Where the person was when an update relaunched the app, so it opens there again. A quit of
/// their own opens on the list, as always.
@MainActor
public enum LastPlace {
  private static let key = "update.lastPlace"

  public static func save(_ model: AppModel, defaults: UserDefaults = .standard, hasWindow: Bool? = nil) {
    var place: [String: Any] = ["left": Date().timeIntervalSince1970]
    place["session"] = model.selectedSessionID
    place["chat"] = model.selectedChatID
    place["tab"] = model.selectedSessionID == nil ? nil : model.detailTab.rawValue
    place["window"] = hasWindow ?? (mainWindow?.isVisible == true || mainWindow?.isMiniaturized == true)
    defaults.set(place, forKey: key)
  }

  /// Goes back there, once. A window that was closed is closed again, unless the person came for it.
  public static func reopen(in model: AppModel, defaults: UserDefaults = .standard, now: Date = Date()) {
    guard let place = defaults.dictionary(forKey: key) else { return }
    defaults.removeObject(forKey: key)
    guard let left = place["left"] as? Double, now.timeIntervalSince1970 - left < 600 else { return }
    if place["window"] as? Bool == false, NSApp?.isActive == false { mainWindow?.close() }
    // A link or a notification has already said where to go.
    guard model.selectedSessionID == nil, let session = place["session"] as? String else { return }
    model.open(sessionID: session, tab: (place["tab"] as? String).flatMap(DetailTab.init), chatID: place["chat"] as? String)
  }

  private static var mainWindow: NSWindow? { NSApp?.windows.first { $0.identifier?.rawValue.hasPrefix("main") == true } }
}
