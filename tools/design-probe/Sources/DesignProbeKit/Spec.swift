import Foundation

/// The measured design spec. It holds only values that stay the same between runs with the same
/// settings: no timestamps, no counts that depend on the user's data, no match scores.
public struct Spec: Sendable, Equatable, Codable {
  public static let schemaVersion = 1

  public var schema: Int
  public var source: Source
  public var settings: Settings
  /// Keyed by appearance: `light` or `dark`.
  public var appearances: [String: AppearanceSpec]
  public var shortcuts: [Shortcut]
  public var scripting: Scripting?
  /// Keyed by interaction id.
  public var motion: [String: MotionSpec]

  public init(
    source: Source, settings: Settings, appearances: [String: AppearanceSpec] = [:],
    shortcuts: [Shortcut] = [], scripting: Scripting? = nil, motion: [String: MotionSpec] = [:]
  ) {
    schema = Spec.schemaVersion
    self.source = source
    self.settings = settings
    self.appearances = appearances
    self.shortcuts = shortcuts
    self.scripting = scripting
    self.motion = motion
  }

  public struct Source: Sendable, Equatable, Codable {
    public var bundleId: String
    public var appVersion: String
    public var osVersion: String

    public init(bundleId: String, appVersion: String, osVersion: String) {
      self.bundleId = bundleId
      self.appVersion = appVersion
      self.osVersion = osVersion
    }
  }

  public struct Settings: Sendable, Equatable, Codable {
    public var windowWidth: Double
    public var windowHeight: Double
    public var accent: String
    public var reduceTransparency: Bool
    /// Capture pixels per point.
    public var scale: Double

    public init(
      windowWidth: Double, windowHeight: Double, accent: String, reduceTransparency: Bool,
      scale: Double
    ) {
      self.windowWidth = windowWidth
      self.windowHeight = windowHeight
      self.accent = accent
      self.reduceTransparency = reduceTransparency
      self.scale = scale
    }
  }

  /// Geometry is reported to the nearest half point: AppKit lays out on that grid at 2x.
  public static func round(_ v: Double) -> Double { (v * 2).rounded() / 2 }

  /// Ratios and curve control points are reported to two decimals.
  public static func round2(_ v: Double) -> Double { (v * 100).rounded() / 100 }

  /// Stable bytes: sorted keys, two-space indent, trailing newline.
  public func encoded() throws -> Data {
    let e = JSONEncoder()
    e.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
    var d = try e.encode(self)
    d.append(0x0A)
    return d
  }

  public static func decode(_ data: Data) throws -> Spec {
    try JSONDecoder().decode(Spec.self, from: data)
  }
}

public struct AppearanceSpec: Sendable, Equatable, Codable {
  /// Per view: kind → geometry.
  public var views: [String: [String: ElementStats]]
  /// Kind → geometry, merged across every view. The diff compares these, so two apps need only
  /// share kind names, not view names.
  public var elements: [String: ElementStats]
  public var colors: [String: RoleColor]
  public var fonts: [String: FontSpec]
  /// Secondary windows, sheets, popovers and menus, keyed by surface id.
  public var surfaces: [String: SurfaceSpec]

  public init(
    views: [String: [String: ElementStats]] = [:], elements: [String: ElementStats] = [:],
    colors: [String: RoleColor] = [:], fonts: [String: FontSpec] = [:],
    surfaces: [String: SurfaceSpec] = [:]
  ) {
    self.views = views
    self.elements = elements
    self.colors = colors
    self.fonts = fonts
    self.surfaces = surfaces
  }

  /// Recomputes `elements` from `views`.
  public mutating func mergeViews() {
    var merged: [String: ElementStats] = [:]
    for (_, kinds) in views {
      for (kind, s) in kinds {
        let m = merged[kind] ?? ElementStats(widths: [], heights: [], xs: [], gaps: [])
        func u(_ a: [Double], _ b: [Double]) -> [Double] { Array(Set(a + b)).sorted() }
        merged[kind] = ElementStats(
          widths: u(m.widths, s.widths), heights: u(m.heights, s.heights), xs: u(m.xs, s.xs),
          gaps: u(m.gaps, s.gaps))
      }
    }
    elements = merged
  }
}

/// A window, sheet, popover or menu that opens over the main window.
public struct SurfaceSpec: Sendable, Equatable, Codable {
  /// `window`, `sheet`, `popover` or `menu`, from its accessibility role.
  public var type: String
  public var width: Double
  public var height: Double
  public var cornerRadius: Double?
  public var background: String?
  public var elements: [String: ElementStats]

  public init(
    type: String, width: Double, height: Double, cornerRadius: Double?, background: String?,
    elements: [String: ElementStats]
  ) {
    self.type = type
    self.width = width
    self.height = height
    self.cornerRadius = cornerRadius
    self.background = background
    self.elements = elements
  }
}

public struct RoleColor: Sendable, Equatable, Codable {
  public var hex: String
  /// Line thickness in points, for separators.
  public var thickness: Double?

  public init(hex: String, thickness: Double? = nil) {
    self.hex = hex
    self.thickness = thickness
  }
}

public struct FontSpec: Sendable, Equatable, Codable {
  /// `default` (SF Pro) or `rounded` (SF Pro Rounded).
  public var design: String
  public var size: Double
  public var weight: String
  /// Extra tracking in points beyond the system font's own size-specific tracking.
  public var tracking: Double

  public init(design: String, size: Double, weight: String, tracking: Double) {
    self.design = design
    self.size = size
    self.weight = weight
    self.tracking = tracking
  }
}

public struct Shortcut: Sendable, Equatable, Codable {
  /// Menu titles from the menu bar down, e.g. `["File", "New To-Do"]`.
  public var path: [String]
  /// Modifier glyphs in the system's order, then the key: `⌃⌥⇧⌘N`.
  public var keys: String

  public init(path: [String], keys: String) {
    self.path = path
    self.keys = keys
  }
}

public struct Scripting: Sendable, Equatable, Codable {
  public var commands: [String]
  public var classes: [String]

  public init(commands: [String], classes: [String]) {
    self.commands = commands
    self.classes = classes
  }
}

public struct MotionSpec: Sendable, Equatable, Codable {
  public var durationMs: Double
  /// Cubic Bézier control points `[x1, y1, x2, y2]`, as in CSS `cubic-bezier()`.
  public var bezier: [Double]
  /// The closest named curve: `linear`, `easeIn`, `easeOut`, `easeInOut` or `spring`.
  public var nearest: String
  /// The capture's frame interval; durations are whole multiples of it.
  public var frameIntervalMs: Double

  public init(durationMs: Double, bezier: [Double], nearest: String, frameIntervalMs: Double) {
    self.durationMs = durationMs
    self.bezier = bezier
    self.nearest = nearest
    self.frameIntervalMs = frameIntervalMs
  }
}
