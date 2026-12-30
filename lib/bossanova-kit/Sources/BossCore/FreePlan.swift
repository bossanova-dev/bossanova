import Foundation

/// The Free plan of one person: how many computers, and how many phones and browsers it covers, and
/// what holds those places. A place moves to another of them at any time, and no agent stops for it.
public struct FreePlan: Sendable, Equatable {
  /// A computer, or a phone or browser.
  public struct Place: Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var isIncluded: Bool
    public var lastUsedAt: Date?
    public var isIPhone: Bool
    /// The device this app runs on.
    public var isThisDevice: Bool

    public init(
      id: String, name: String, isIncluded: Bool, lastUsedAt: Date? = nil, isIPhone: Bool = false, isThisDevice: Bool = false
    ) {
      self.id = id
      self.name = name
      self.isIncluded = isIncluded
      self.lastUsedAt = lastUsedAt
      self.isIPhone = isIPhone
      self.isThisDevice = isThisDevice
    }
  }

  /// Zero is any number, as for somebody with a seat in another organization that pays.
  public var maxComputers: Int
  public var maxDevices: Int
  public var computers: [Place]
  public var devices: [Place]
  /// Other phones or browsers hold every place, so this one shows nothing until it takes one.
  public var isThisDeviceLeftOut: Bool

  public init(maxComputers: Int, maxDevices: Int, computers: [Place] = [], devices: [Place] = [], isThisDeviceLeftOut: Bool = false) {
    self.maxComputers = maxComputers
    self.maxDevices = maxDevices
    self.computers = computers
    self.devices = devices
    self.isThisDeviceLeftOut = isThisDeviceLeftOut
  }

  static func counted(_ n: Int, _ one: String, _ more: String) -> String { n == 1 ? "one \(one)" : "\(n) \(more)" }

  public static func computers(_ n: Int) -> String { counted(n, "computer", "computers") }

  public var coveredDevices: String { maxDevices == 0 ? "any phone or browser" : Self.counted(maxDevices, "phone or browser", "phones and browsers") }

  /// "One computer, and one phone or browser"; nil without a limit.
  public var covers: String? {
    guard maxComputers > 0 else { return nil }
    let words = "\(Self.computers(maxComputers)), and \(coveredDevices)"
    return words.prefix(1).uppercased() + words.dropFirst()
  }

  /// The title of the page in place of everything on a phone without a place.
  public var devicesTitle: String { "Free covers \(coveredDevices)" }

  /// The computers no phone or browser shows. They keep working.
  public var leftOut: [Place] { maxComputers > 0 ? computers.filter { !$0.isIncluded } : [] }

  /// For somebody with more computers than Free covers: which are shown, and which are not.
  public var leftOutNote: String? {
    let hidden = leftOut
    guard !hidden.isEmpty else { return nil }
    let list = { (places: [Place]) in places.map(\.name).formatted(.list(type: .and).locale(Locale(identifier: "en_US"))) }
    let shown = computers.filter(\.isIncluded)
    let seen = shown.isEmpty ? "" : "You see \(list(shown)) here. "
    let rest = hidden.count == 1 ? "\(list(hidden)) keeps working, but isn’t shown." : "\(list(hidden)) keep working, but aren’t shown."
    return "Free now covers \(Self.computers(maxComputers)). \(seen)\(rest)"
  }

  /// The devices worth a row: those with a place, this one, and the latest few others, since browsers
  /// that were opened once would pile up.
  public var listedDevices: [Place] {
    let shown = devices.filter { $0.isIncluded || $0.isThisDevice }
    return shown + devices.filter { !$0.isIncluded && !$0.isThisDevice }.prefix(3)
  }

  public static func computerDetail(_ place: Place) -> String {
    place.isIncluded ? "Shown on your phone or in your browser" : "Not shown. Work on this computer carries on."
  }

  public static let offer = "Cloud is $9 a month per seat, for as many as you like, teams, triggers and webhooks."
}

/// Why the cloud does not take this Mac: the Free plan's places are held by others.
public struct FreePlanRefusal: Sendable, Equatable {
  public var maxComputers: Int
  /// The computer that holds the place; empty when the cloud did not say.
  public var holder: String

  public init(maxComputers: Int, holder: String = "") {
    self.maxComputers = maxComputers
    self.holder = holder
  }

  public static let title = "Not shown in your browser or on your phone"

  public var detail: String {
    let covers = "Free covers \(FreePlan.computers(maxComputers))"
    guard maxComputers == 1 else { return "\(covers), and others have the places. Your agents on all of them keep working." }
    return "\(covers), and \(holder.isEmpty ? "another one" : holder) has the place. Your agents on both keep working."
  }
}
