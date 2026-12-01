import AppKit
import DesignProbeKit
import Foundation

/// The user's settings that a run changes, saved before the run and put back after it.
struct SystemState: Codable, Equatable {
  var dark: Bool
  var accent: Int?
  var highlight: String?
  var reduceTransparency: Bool
  var window: Rect?

  /// Saved at a fixed path, so `design-probe restore` can recover after a crash.
  static let file: URL = {
    let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("design-probe", isDirectory: true)
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return dir.appendingPathComponent("restore.json")
  }()

  static let accents: [String: (Int?, String?)] = [
    "multicolor": (nil, nil),
    "graphite": (-1, "0.847059 0.847059 0.862745 Graphite"),
    "red": (0, "1.000000 0.733333 0.721569 Red"),
    "orange": (1, "1.000000 0.874510 0.701961 Orange"),
    "yellow": (2, "1.000000 0.937255 0.690196 Yellow"),
    "green": (3, "0.752941 0.964706 0.678431 Green"),
    "blue": (4, "0.698039 0.843137 1.000000 Blue"),
    "purple": (5, "0.968627 0.831373 1.000000 Purple"),
    "pink": (6, "1.000000 0.749020 0.823529 Pink"),
  ]

  static func current(window: Rect?) -> SystemState {
    let g = UserDefaults(suiteName: UserDefaults.globalDomain)
    let ua = UserDefaults(suiteName: "com.apple.universalaccess")
    return SystemState(
      dark: g?.string(forKey: "AppleInterfaceStyle") == "Dark",
      accent: g?.object(forKey: "AppleAccentColor") as? Int,
      highlight: g?.string(forKey: "AppleHighlightColor"),
      reduceTransparency: ua?.bool(forKey: "reduceTransparency") ?? false,
      window: window)
  }

  func save() throws {
    try JSONEncoder().encode(self).write(to: Self.file, options: .atomic)
  }

  static func saved() -> SystemState? {
    guard let d = try? Data(contentsOf: file) else { return nil }
    return try? JSONDecoder().decode(SystemState.self, from: d)
  }

  static func clearSaved() { try? FileManager.default.removeItem(at: file) }

  /// Applies every setting except the window frame, which needs the app's window.
  func apply() throws {
    try Self.setDark(dark)
    try Self.setAccent(accent, highlight: highlight)
    try Self.setReduceTransparency(reduceTransparency)
  }

  static func setDark(_ on: Bool) throws {
    // SkyLight switches the appearance without an Automation prompt for System Events.
    typealias SetTheme = @convention(c) (Bool) -> Void
    if let h = dlopen("/System/Library/PrivateFrameworks/SkyLight.framework/SkyLight", RTLD_NOW),
      let sym = dlsym(h, "SLSSetAppearanceThemeLegacy")
    {
      unsafeBitCast(sym, to: SetTheme.self)(on)
      return
    }
    try run(
      "/usr/bin/osascript",
      ["-e", "tell application \"System Events\" to tell appearance preferences to set dark mode to \(on)"])
  }

  static func setAccent(_ accent: Int?, highlight: String?) throws {
    if let accent {
      try run("/usr/bin/defaults", ["write", "-g", "AppleAccentColor", "-int", String(accent)])
    } else {
      try? run("/usr/bin/defaults", ["delete", "-g", "AppleAccentColor"])
    }
    if let highlight {
      try run("/usr/bin/defaults", ["write", "-g", "AppleHighlightColor", "-string", highlight])
    } else {
      try? run("/usr/bin/defaults", ["delete", "-g", "AppleHighlightColor"])
    }
    let dnc = DistributedNotificationCenter.default()
    dnc.postNotificationName(.init("AppleColorPreferencesChangedNotification"), object: nil, userInfo: nil, deliverImmediately: true)
    dnc.postNotificationName(.init("AppleAquaColorVariantChanged"), object: nil, userInfo: nil, deliverImmediately: true)
  }

  static func setReduceTransparency(_ on: Bool) throws {
    // UniversalAccess's setter updates the preference and notifies running apps, which a plain
    // `defaults write` does not.
    typealias Setter = @convention(c) (Bool) -> Void
    if let h = dlopen("/System/Library/PrivateFrameworks/UniversalAccess.framework/UniversalAccess", RTLD_NOW),
      let sym = dlsym(h, "UAReduceTransparencySetEnabled")
    {
      unsafeBitCast(sym, to: Setter.self)(on)
      return
    }
    try run("/usr/bin/defaults", ["write", "com.apple.universalaccess", "reduceTransparency", "-bool", on ? "true" : "false"])
  }

  @discardableResult
  static func run(_ path: String, _ args: [String]) throws -> String {
    let p = Process()
    p.executableURL = URL(fileURLWithPath: path)
    p.arguments = args
    let out = Pipe()
    p.standardOutput = out
    p.standardError = out
    try p.run()
    p.waitUntilExit()
    let s = String(decoding: out.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
    if p.terminationStatus != 0 {
      throw ProbeError.message("\(path) \(args.joined(separator: " ")) failed: \(s)")
    }
    return s
  }
}
