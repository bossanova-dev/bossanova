import Foundation

/// What to measure in one app and how to drive it. Profiles are committed; their output spec is
/// committed; captures never are.
public struct Profile: Sendable, Equatable, Codable {
  public var app: App
  /// Window frame in points, top-left of the main display.
  public var window: Rect
  /// System accent: `blue`, `purple`, `pink`, `red`, `orange`, `yellow`, `green` or `graphite`.
  public var accent: String
  public var appearances: [String]
  /// Steps run once after launch, before any view, in each appearance.
  public var prepare: [Step]?
  public var kinds: [KindRule]
  public var views: [View]
  public var textRoles: [TextRole]
  public var colors: [ColorRole]
  public var interactions: [Interaction]
  /// Secondary windows, sheets, popovers and menus, measured in each appearance.
  public var surfaces: [Surface]?
  /// Throwaway data the run creates before measuring and removes afterwards, so interactions
  /// never touch the user's own items.
  public var fixture: Fixture?
  /// Path of the app's scripting dictionary inside its bundle.
  public var sdef: String?

  public struct App: Sendable, Equatable, Codable {
    public var bundleId: String
  }

  public struct View: Sendable, Equatable, Codable {
    public var id: String
    public var enter: [Step]
  }

  /// Text inside elements of `kind` is matched against system fonts.
  public struct TextRole: Sendable, Equatable, Codable {
    public var role: String
    public var kind: String
    public var view: String
    /// Steps run in the view before capturing, such as selecting a row.
    public var before: [Step]?
    /// Observations to match; the role's font is their majority vote.
    public var samples: Int?
  }

  public struct ColorRole: Sendable, Equatable, Codable {
    public var role: String
    public var view: String
    public var kind: String
    public var index: Int?
    public var before: [Step]?
    /// `fill` (most frequent colour), `ink` (text colour) or `rule` (a horizontal line).
    public var sample: String
    /// Points trimmed from every edge of the element before sampling.
    public var inset: Double?
  }

  public struct Interaction: Sendable, Equatable, Codable {
    public var id: String
    public var view: String
    /// Steps run before recording starts.
    public var setup: [Step]?
    /// The steps whose animation is measured.
    public var action: [Step]
    /// Steps that put the app back the way setup left it, run after each trial.
    public var undo: [Step]?
    public var progress: ProgressMethod?
    /// Window-relative region to analyse; the whole window when absent.
    public var region: Rect?
    public var trials: Int?
    /// Seconds to record after the action.
    public var record: Double?
  }
}

extension Profile {
  public struct Surface: Sendable, Equatable, Codable {
    public var id: String
    public var view: String
    public var open: [Step]
    public var close: [Step]
  }

  public struct Fixture: Sendable, Equatable, Codable {
    public var create: [Step]
    public var remove: [Step]
  }
}

/// Where an input lands: an element of a kind, or a fixed window-relative point.
public struct Target: Sendable, Equatable, Codable {
  public var kind: String?
  public var index: Int?
  /// Fractional point inside the element, (0.5, 0.5) by default.
  public var at: [Double]?
  /// Window-relative point in points, used when `kind` is absent.
  public var point: [Double]?
}

public enum Step: Sendable, Equatable, Codable {
  case key(String)
  case menu([String])
  case click(Target)
  case doubleClick(Target)
  case drag(from: Target, to: Target)
  case type(String)
  case wait(Double)
  /// Opens a URL, such as an app's URL scheme.
  case url(String)
  /// Runs AppleScript source.
  case script(String)
  /// Right-clicks a target.
  case rightClick(Target)

  private enum CodingKeys: String, CodingKey {
    case key, menu, click, doubleClick, drag, type, wait, url, script, rightClick
  }

  private struct DragBody: Codable {
    var from: Target
    var to: Target
  }

  public init(from decoder: Decoder) throws {
    let c = try decoder.container(keyedBy: CodingKeys.self)
    guard c.allKeys.count == 1, let k = c.allKeys.first else {
      throw DecodingError.dataCorrupted(
        .init(codingPath: decoder.codingPath, debugDescription: "a step has exactly one key"))
    }
    switch k {
    case .key: self = .key(try c.decode(String.self, forKey: k))
    case .menu: self = .menu(try c.decode([String].self, forKey: k))
    case .click: self = .click(try c.decode(Target.self, forKey: k))
    case .doubleClick: self = .doubleClick(try c.decode(Target.self, forKey: k))
    case .drag:
      let d = try c.decode(DragBody.self, forKey: k)
      self = .drag(from: d.from, to: d.to)
    case .type: self = .type(try c.decode(String.self, forKey: k))
    case .wait: self = .wait(try c.decode(Double.self, forKey: k))
    case .url: self = .url(try c.decode(String.self, forKey: k))
    case .script: self = .script(try c.decode(String.self, forKey: k))
    case .rightClick: self = .rightClick(try c.decode(Target.self, forKey: k))
    }
  }

  public func encode(to encoder: Encoder) throws {
    var c = encoder.container(keyedBy: CodingKeys.self)
    switch self {
    case .key(let v): try c.encode(v, forKey: .key)
    case .menu(let v): try c.encode(v, forKey: .menu)
    case .click(let v): try c.encode(v, forKey: .click)
    case .doubleClick(let v): try c.encode(v, forKey: .doubleClick)
    case .drag(let f, let t): try c.encode(DragBody(from: f, to: t), forKey: .drag)
    case .type(let v): try c.encode(v, forKey: .type)
    case .wait(let v): try c.encode(v, forKey: .wait)
    case .url(let v): try c.encode(v, forKey: .url)
    case .script(let v): try c.encode(v, forKey: .script)
    case .rightClick(let v): try c.encode(v, forKey: .rightClick)
    }
  }
}

extension Profile {
  public static func load(_ url: URL) throws -> Profile {
    try JSONDecoder().decode(Profile.self, from: Data(contentsOf: url))
  }
}

/// A parsed key chord such as `cmd+shift+n`.
public struct KeyChord: Sendable, Equatable {
  public var keyCode: UInt16
  public var command = false
  public var shift = false
  public var option = false
  public var control = false

  static let codes: [String: UInt16] = [
    "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11,
    "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21,
    "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31,
    "u": 32, "[": 33, "i": 34, "p": 35, "return": 36, "l": 37, "j": 38, "'": 39, "k": 40,
    ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46, ".": 47, "tab": 48, "space": 49,
    "`": 50, "delete": 51, "escape": 53, "left": 123, "right": 124, "down": 125, "up": 126,
  ]

  /// Parses `mod+mod+key`. Modifiers: `cmd`, `shift`, `opt`, `ctrl`.
  public static func parse(_ s: String) -> KeyChord? {
    let parts = s.lowercased().split(separator: "+").map(String.init)
    guard let key = parts.last, let code = codes[key] else { return nil }
    var k = KeyChord(keyCode: code)
    for m in parts.dropLast() {
      switch m {
      case "cmd": k.command = true
      case "shift": k.shift = true
      case "opt", "alt": k.option = true
      case "ctrl": k.control = true
      default: return nil
      }
    }
    return k
  }
}

/// Formats a menu item's key equivalent the way menus show it. `modifiers` is the
/// `AXMenuItemCmdModifiers` mask: 1 shift, 2 option, 4 control, 8 no command.
public func formatShortcut(char: String, modifiers: Int) -> String {
  var s = ""
  if modifiers & 4 != 0 { s += "⌃" }
  if modifiers & 2 != 0 { s += "⌥" }
  if modifiers & 1 != 0 { s += "⇧" }
  if modifiers & 8 == 0 { s += "⌘" }
  return s + char.uppercased()
}
