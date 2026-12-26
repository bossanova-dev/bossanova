import BossClient
import BossCore
import Foundation
#if canImport(AppKit)
import AppKit
#else
import UIKit
#endif

/// The few things the app model asks of the system it runs on.
@MainActor
public enum Platform {
  /// Opens a link outside the app: in the default browser, or the app that claims it.
  public static func open(_ url: URL) {
    #if canImport(AppKit)
    NSWorkspace.shared.open(url)
    #else
    UIApplication.shared.open(url)
    #endif
  }

  public static func copy(_ words: String) {
    #if canImport(AppKit)
    NSPasteboard.general.clearContents()
    NSPasteboard.general.setString(words, forType: .string)
    #else
    UIPasteboard.general.string = words
    #endif
  }

  static var isActive: Bool {
    #if canImport(AppKit)
    NSApp?.isActive ?? false
    #else
    UIApplication.shared.applicationState == .active
    #endif
  }

  /// Applies the theme to every window. On iOS the root view does it, with `preferredColorScheme`.
  static func apply(_ theme: AppTheme) {
    #if canImport(AppKit)
    switch theme {
    case .system: NSApp?.appearance = nil
    case .light: NSApp?.appearance = NSAppearance(named: .aqua)
    case .dark: NSApp?.appearance = NSAppearance(named: .darkAqua)
    }
    #endif
  }
}

extension ThisDevice {
  /// The device's own name; iOS gives an app only the model's.
  static func hostName() async -> String? {
    #if canImport(AppKit)
    await Task.detached(priority: .userInitiated) { Host.current().localizedName }.value
    #else
    await MainActor.run { UIDevice.current.name }
    #endif
  }

  static func joinLabel(hostName: String?) -> String {
    #if canImport(AppKit)
    return DeviceJoin.macLabel(hostName: hostName)
    #else
    let name = (hostName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    return DeviceJoin.truncateLabel(name.isEmpty || name == "iPhone" ? appName : "\(appName) on \(name)")
    #endif
  }
}
